package main

import (
	"fmt"
	"io"
	"math"
	"sort"
	"time"
)

type latencySummary struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	P99 float64 `json:"p99_ms"`
	Max float64 `json:"max_ms"`
}

type operationReport struct {
	Operation string           `json:"operation"`
	Attempted int64            `json:"attempted"`
	Succeeded int64            `json:"succeeded"`
	Failed    int64            `json:"failed"`
	LatencyMS latencySummary   `json:"latency_ms"`
	Statuses  map[string]int64 `json:"statuses,omitempty"`
}

type requestReport struct {
	Total            int64             `json:"total"`
	Succeeded        int64             `json:"succeeded"`
	Failed           int64             `json:"failed"`
	MeasuredSeconds  float64           `json:"measured_seconds"`
	SuccessPerSecond float64           `json:"success_per_second"`
	LatencyMS        latencySummary    `json:"latency_ms"`
	Operations       []operationReport `json:"operations"`
	FailureSamples   []string          `json:"failure_samples,omitempty"`
}

type setupReport struct {
	AccountsRequested   int     `json:"accounts_requested"`
	AccountsProvisioned int     `json:"accounts_provisioned"`
	ProjectsCreated     int     `json:"projects_created"`
	TasksSeeded         int     `json:"tasks_seeded"`
	ImportSeconds       float64 `json:"import_seconds"`
	ProvisionSeconds    float64 `json:"provision_seconds"`
	ProjectSeconds      float64 `json:"project_setup_seconds"`
	SeedSeconds         float64 `json:"seed_seconds"`
}

type loadReport struct {
	OnlineRequested                int     `json:"online_requested"`
	RestConcurrency                int     `json:"rest_concurrency"`
	ThinkTimeMS                    float64 `json:"think_time_ms"`
	DurationSeconds                float64 `json:"duration_seconds"`
	StreamsConnectedInitial        int64   `json:"streams_connected_initial"`
	StreamsPeak                    int64   `json:"streams_peak"`
	StreamErrors                   int64   `json:"stream_errors"`
	SSECommentLines                int64   `json:"sse_comment_lines"`
	SSEEventsReceived              int64   `json:"sse_events_received"`
	NotificationsExpected          int64   `json:"notifications_expected"`
	NotificationsReceived          int64   `json:"notifications_received"`
	NotificationMismatchRecipients int     `json:"notification_mismatch_recipients"`
}

type scaleReport struct {
	Status      string        `json:"status"`
	Passed      bool          `json:"passed"`
	RunID       string        `json:"run_id"`
	Target      string        `json:"target"`
	GeneratedAt string        `json:"generated_at"`
	Setup       setupReport   `json:"setup"`
	Load        loadReport    `json:"load"`
	Requests    requestReport `json:"requests"`
	SafetyNotes []string      `json:"safety_notes"`
	Error       string        `json:"error,omitempty"`
}

type opSamples struct {
	succeeded int64
	failed    int64
	latencies []float64
	statuses  map[string]int64
}

type sampleCollector struct {
	ops map[string]*opSamples
}

func newSampleCollector() *sampleCollector {
	return &sampleCollector{ops: make(map[string]*opSamples)}
}

func (c *sampleCollector) record(op string, expectedStatus int, status int, latency time.Duration, err error) {
	s := c.ops[op]
	if s == nil {
		s = &opSamples{statuses: make(map[string]int64)}
		c.ops[op] = s
	}
	s.latencies = append(s.latencies, float64(latency)/float64(time.Millisecond))
	key := fmt.Sprintf("%d", status)
	if err != nil || status != expectedStatus {
		s.failed++
		if status == 0 {
			key = "network_error"
		} else {
			key = fmt.Sprintf("http_%d", status)
		}
	} else {
		s.succeeded++
		key = fmt.Sprintf("http_%d", status)
	}
	s.statuses[key]++
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p*float64(len(sorted)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}

func summarizeLatencies(samples []float64) latencySummary {
	if len(samples) == 0 {
		return latencySummary{}
	}
	sort.Float64s(samples)
	return latencySummary{
		P50: round2(percentile(samples, 0.50)),
		P95: round2(percentile(samples, 0.95)),
		P99: round2(percentile(samples, 0.99)),
		Max: round2(samples[len(samples)-1]),
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

var operationOrder = []string{
	"list_my_todo", "list_project_tasks", "get_task", "get_history", "list_notifications", "create_task",
}

func (c *sampleCollector) summarize(measured time.Duration) requestReport {
	report := requestReport{MeasuredSeconds: round2(measured.Seconds())}
	var all []float64
	for _, name := range operationOrder {
		s := c.ops[name]
		if s == nil {
			s = &opSamples{}
		}
		op := operationReport{
			Operation: name, Attempted: s.succeeded + s.failed, Succeeded: s.succeeded, Failed: s.failed,
			LatencyMS: summarizeLatencies(s.latencies), Statuses: s.statuses,
		}
		report.Operations = append(report.Operations, op)
		report.Total += op.Attempted
		report.Succeeded += op.Succeeded
		report.Failed += op.Failed
		all = append(all, s.latencies...)
	}
	report.LatencyMS = summarizeLatencies(all)
	if measured > 0 {
		report.SuccessPerSecond = round2(float64(report.Succeeded) / measured.Seconds())
	}
	return report
}

func expectedStatus(op string) int {
	if op == "create_task" {
		return 201
	}
	return 200
}

func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 32<<20))
	_ = body.Close()
}
