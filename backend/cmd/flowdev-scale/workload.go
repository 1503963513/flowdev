package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type virtualUser struct {
	account        int
	project        int
	position       int
	projectID      string
	membersPer     int
	activePer      int
	token          string
	accounts       []account
	projects       []projectRecord
	tasksByProject [][]string
	cfg            config
	collector      *sampleCollector
	expected       *[]atomic.Int64
	failures       *failureSamples
}

type failureSamples struct {
	mu    sync.Mutex
	items []string
}

func (f *failureSamples) add(message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) < 8 {
		f.items = append(f.items, truncateRunes(message, 220))
	}
}

func (f *failureSamples) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.items...)
}

type workloadResult struct {
	report   loadReport
	requests requestReport
	err      error
}

func runWorkload(ctx context.Context, cfg config, accounts []account, projects []projectRecord, tasksByProject [][]string) workloadResult {
	var result workloadResult
	activePer := cfg.Concurrency / cfg.Projects
	membersPer := cfg.Accounts / cfg.Projects
	online := make([]int, 0, cfg.Concurrency)
	for p := 0; p < cfg.Projects; p++ {
		for j := 0; j < activePer; j++ {
			online = append(online, p*membersPer+j)
		}
	}
	result.report = loadReport{
		OnlineRequested: cfg.Concurrency, RestConcurrency: cfg.Concurrency,
		ThinkTimeMS:     round2(float64(cfg.ThinkTime) / float64(time.Millisecond)),
		DurationSeconds: cfg.Duration.Seconds(),
	}
	expected := make([]atomic.Int64, cfg.Concurrency)
	received := make([]atomic.Int64, cfg.Concurrency)
	var connected atomic.Int64
	var peak atomic.Int64
	var streamErrors atomic.Int64
	var commentLines atomic.Int64

	streamCtx, stopStreams := context.WithCancel(ctx)
	defer stopStreams()
	streamClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true,
			MaxIdleConns: cfg.Concurrency + 4, MaxIdleConnsPerHost: cfg.Concurrency + 4,
			ResponseHeaderTimeout: cfg.RequestTimeout, TLSHandshakeTimeout: cfg.RequestTimeout,
			IdleConnTimeout: 90 * time.Second, DisableCompression: true,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	type startSignal struct {
		index int
		err   error
	}
	started := make(chan startSignal, cfg.Concurrency)
	var streamWG sync.WaitGroup
	for workerIndex, accountIndex := range online {
		streamWG.Add(1)
		go func(workerIndex, accountIndex int) {
			defer streamWG.Done()
			req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, cfg.BaseURL+"/api/v1/notifications/stream", nil)
			if err != nil {
				streamErrors.Add(1)
				started <- startSignal{workerIndex, errors.New("build stream request")}
				return
			}
			req.Header.Set("Authorization", "Bearer "+accounts[accountIndex].Token)
			req.Header.Set("Accept", "text/event-stream")
			resp, err := streamClient.Do(req)
			if err != nil {
				streamErrors.Add(1)
				if streamCtx.Err() == nil {
					started <- startSignal{workerIndex, errors.New("stream handshake failed")}
				}
				return
			}
			if resp.StatusCode != http.StatusOK || !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
				drainAndClose(resp.Body)
				streamErrors.Add(1)
				started <- startSignal{workerIndex, fmt.Errorf("stream handshake returned HTTP %d", resp.StatusCode)}
				return
			}
			now := connected.Add(1)
			for {
				old := peak.Load()
				if now <= old || peak.CompareAndSwap(old, now) {
					break
				}
			}
			started <- startSignal{index: workerIndex}
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 4096), 64*1024)
			event := ""
			for scanner.Scan() {
				line := scanner.Text()
				if line == "" {
					event = ""
					continue
				}
				if strings.HasPrefix(line, ":") {
					commentLines.Add(1)
					continue
				}
				if strings.HasPrefix(line, "event:") {
					event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
					continue
				}
				if !strings.HasPrefix(line, "data:") {
					continue
				}
				if event == "notification" {
					var notification struct {
						ID         string `json:"id"`
						Kind       string `json:"kind"`
						Accessible bool   `json:"accessible"`
					}
					if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &notification); err != nil || notification.ID == "" {
						streamErrors.Add(1)
					} else {
						received[workerIndex].Add(1)
					}
				}
			}
			connected.Add(-1)
			_ = resp.Body.Close()
			if streamCtx.Err() == nil {
				streamErrors.Add(1)
			}
		}(workerIndex, accountIndex)
	}
	allStarted := true
	for i := 0; i < cfg.Concurrency; i++ {
		select {
		case signal := <-started:
			if signal.err != nil {
				allStarted = false
				result.err = fmt.Errorf("opening notification streams: %w", signal.err)
			}
		case <-time.After(cfg.RequestTimeout + time.Second):
			allStarted = false
			result.err = errors.New("timed out waiting for notification streams")
		case <-ctx.Done():
			allStarted = false
			result.err = ctx.Err()
		}
		if !allStarted {
			break
		}
	}
	result.report.StreamsConnectedInitial = connected.Load()
	result.report.StreamsPeak = peak.Load()
	if !allStarted {
		stopStreams()
		streamWG.Wait()
		result.report.StreamErrors = streamErrors.Load()
		return result
	}

	workClient := newHTTPClient(cfg.RequestTimeout, cfg.Concurrency*2+8)
	api := &apiClient{baseURL: cfg.BaseURL, client: workClient}
	failures := &failureSamples{}
	collectors := make([]*sampleCollector, cfg.Concurrency)
	startGate := make(chan struct{})
	var restWG sync.WaitGroup
	begin := time.Now()
	endAt := begin.Add(cfg.Duration)
	for workerIndex, accountIndex := range online {
		collectors[workerIndex] = newSampleCollector()
		vu := &virtualUser{
			account: accountIndex, project: workerIndex / activePer, position: workerIndex % activePer,
			membersPer: membersPer, activePer: activePer, token: accounts[accountIndex].Token,
			accounts: accounts, projects: projects, tasksByProject: tasksByProject,
			cfg: cfg, collector: collectors[workerIndex], expected: &expected, failures: failures,
		}
		restWG.Add(1)
		go func(vu *virtualUser, workerIndex int) {
			defer restWG.Done()
			<-startGate
			random := rand.New(rand.NewSource(int64(104729 + workerIndex*7919)))
			sequence := 0
			for {
				if !time.Now().Before(endAt) || ctx.Err() != nil {
					return
				}
				op, method, path, body, recipient := vu.nextOperation(random, &sequence)
				reqCtx, cancel := context.WithTimeout(ctx, cfg.RequestTimeout)
				startedAt := time.Now()
				status, raw, err := api.do(reqCtx, method, path, vu.token, body)
				if err == nil {
					err = validateOperationResponse(op, status, raw)
				} else if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
					err = errors.New("request timeout")
				}
				cancel()
				elapsed := time.Since(startedAt)
				vu.collector.record(op, expectedStatus(op), status, elapsed, err)
				if err != nil {
					if status != 0 {
						failures.add(fmt.Sprintf("%s: %s", op, apiErrorSummary(status, raw)))
					} else {
						failures.add(fmt.Sprintf("%s: %s", op, err.Error()))
					}
				} else if op == "create_task" && recipient >= 0 {
					expected[recipient].Add(1)
				}
				if cfg.ThinkTime > 0 {
					remaining := time.Until(endAt)
					if remaining <= 0 {
						return
					}
					pause := cfg.ThinkTime
					if pause > remaining {
						pause = remaining
					}
					timer := time.NewTimer(pause)
					select {
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						return
					}
				}
			}
		}(vu, workerIndex)
	}
	close(startGate)
	restWG.Wait()
	measured := time.Since(begin)
	workClient.CloseIdleConnections()
	combined := newSampleCollector()
	combined.ops = make(map[string]*opSamples)
	for _, local := range collectors {
		for name, samples := range local.ops {
			target := combined.ops[name]
			if target == nil {
				target = &opSamples{statuses: make(map[string]int64)}
				combined.ops[name] = target
			}
			target.succeeded += samples.succeeded
			target.failed += samples.failed
			target.latencies = append(target.latencies, samples.latencies...)
			for status, count := range samples.statuses {
				target.statuses[status] += count
			}
		}
	}
	result.requests = combined.summarize(measured)
	var expectedTotal atomic.Int64
	for i := range expected {
		expectedTotal.Add(expected[i].Load())
	}
	result.report.NotificationsExpected = expectedTotal.Load()
	drainDeadline := time.Now().Add(cfg.DrainTimeout)
	for {
		var totalReceived int64
		allDelivered := true
		for i := range expected {
			got := received[i].Load()
			totalReceived += got
			if got < expected[i].Load() {
				allDelivered = false
			}
		}
		result.report.NotificationsReceived = totalReceived
		if allDelivered || time.Now().After(drainDeadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mismatches := 0
	for i := range expected {
		if received[i].Load() != expected[i].Load() {
			mismatches++
		}
	}
	result.report.NotificationMismatchRecipients = mismatches
	stopStreams()
	streamWG.Wait()
	result.report.StreamsPeak = peak.Load()
	result.report.StreamErrors = streamErrors.Load()
	result.report.SSECommentLines = commentLines.Load()
	result.report.SSEEventsReceived = result.report.NotificationsReceived
	result.requests.FailureSamples = failures.snapshot()
	return result
}

func (vu *virtualUser) nextOperation(random *rand.Rand, sequence *int) (op, method, path string, body any, recipient int) {
	*sequence = *sequence + 1
	project := vu.projects[vu.project]
	switch weighted := random.Intn(100); {
	case weighted < 25:
		return "list_my_todo", http.MethodGet, "/api/v1/tasks?scope=todo&page_size=20", nil, -1
	case weighted < 45:
		return "list_project_tasks", http.MethodGet, fmt.Sprintf("/api/v1/projects/%s/tasks?status=all&page_size=20&sort=updated_desc", project.ID), nil, -1
	case weighted < 60:
		tasks := vu.tasksByProject[vu.project]
		return "get_task", http.MethodGet, "/api/v1/tasks/" + tasks[random.Intn(len(tasks))], nil, -1
	case weighted < 69:
		return "list_notifications", http.MethodGet, "/api/v1/notifications?status=all&page_size=20", nil, -1
	case weighted < 79:
		tasks := vu.tasksByProject[vu.project]
		return "get_history", http.MethodGet, fmt.Sprintf("/api/v1/tasks/%s/history?page_size=20", tasks[random.Intn(len(tasks))]), nil, -1
	default:
		offset := 1 + random.Intn(vu.activePer-1)
		recipientPosition := (vu.position + offset) % vu.activePer
		recipient = vu.project*vu.activePer + recipientPosition
		assignee := &vu.accounts[recipientAccountIndex(vu, recipient)]
		payload := map[string]any{
			"title":       fmt.Sprintf("规模负载 %s W%03d N%04d", vu.cfg.RunID, recipientAccountIndex(vu, recipient), *sequence),
			"description": "200 并发混合流量期间创建的普通开发任务", "priority": "normal", "assignee_id": assignee.ID,
		}
		return "create_task", http.MethodPost, fmt.Sprintf("/api/v1/projects/%s/tasks", project.ID), payload, recipient
	}
}

func recipientAccountIndex(vu *virtualUser, recipient int) int {
	return vu.project*vu.membersPer + recipient%vu.activePer
}

func validateOperationResponse(op string, status int, raw []byte) error {
	if status != expectedStatus(op) {
		return fmt.Errorf("unexpected status %d", status)
	}
	switch op {
	case "create_task", "get_task":
		var item struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &item); err != nil || item.ID == "" {
			return errors.New("invalid task response")
		}
	default:
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(raw, &page); err != nil || page.Items == nil {
			return errors.New("invalid page response")
		}
	}
	return nil
}
