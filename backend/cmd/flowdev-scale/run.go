package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func runScale(ctx context.Context, cfg config) (*scaleReport, error) {
	report := &scaleReport{
		Status: "running", RunID: cfg.RunID, Target: cfg.BaseURL,
		SafetyNotes: []string{
			"Run only against a fresh disposable environment. The tool creates accounts and projects through public APIs and does not delete them.",
			"Results cover the measured synthetic workload and configured resources; they do not prove production capacity or disaster recovery.",
		},
	}
	setupCtx, cancelSetup := context.WithTimeout(ctx, cfg.SetupTimeout)
	defer cancelSetup()
	setupAPI := &apiClient{baseURL: cfg.BaseURL, client: newHTTPClient(cfg.SetupTimeout, cfg.Concurrency+8)}
	adminSession, err := authenticateAdmin(setupCtx, cfg, setupAPI)
	if err != nil {
		return failReport(report, fmt.Errorf("administrator authentication: %w", err))
	}
	accounts := initAccounts(cfg)
	report.Setup.AccountsRequested = cfg.Accounts
	started := time.Now()
	if err := importAccounts(setupCtx, cfg, setupAPI, adminSession.Token, accounts); err != nil {
		return failReport(report, fmt.Errorf("bulk import %d accounts: %w", cfg.Accounts, err))
	}
	report.Setup.ImportSeconds = round2(time.Since(started).Seconds())

	started = time.Now()
	if err := provisionAccounts(setupCtx, cfg, setupAPI, accounts); err != nil {
		report.Setup.AccountsProvisioned = countProvisioned(accounts)
		report.Setup.ProvisionSeconds = round2(time.Since(started).Seconds())
		return failReport(report, err)
	}
	report.Setup.ProvisionSeconds = round2(time.Since(started).Seconds())
	report.Setup.AccountsProvisioned = countProvisioned(accounts)

	started = time.Now()
	projects, err := createProjects(setupCtx, cfg, setupAPI, adminSession.Token, accounts)
	report.Setup.ProjectsCreated = len(projects)
	report.Setup.ProjectSeconds = round2(time.Since(started).Seconds())
	if err != nil {
		return failReport(report, err)
	}
	started = time.Now()
	tasksByProject, seeded, err := seedTasks(setupCtx, cfg, setupAPI, accounts, projects)
	report.Setup.TasksSeeded = seeded
	report.Setup.SeedSeconds = round2(time.Since(started).Seconds())
	if err != nil {
		return failReport(report, err)
	}
	// Baseline data is complete. Release the setup deadline before running the
	// bounded load phase, which manages its own per-request timeouts.
	cancelSetup()
	setupAPI.client.CloseIdleConnections()

	result := runWorkload(ctx, cfg, accounts, projects, tasksByProject)
	report.Load = result.report
	report.Requests = result.requests
	report.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	var problems []string
	if result.err != nil {
		problems = append(problems, result.err.Error())
	}
	if report.Load.StreamsPeak != int64(cfg.Concurrency) || report.Load.StreamsConnectedInitial != int64(cfg.Concurrency) {
		problems = append(problems, fmt.Sprintf("expected %d simultaneous SSE sessions, peak was %d", cfg.Concurrency, report.Load.StreamsPeak))
	}
	if report.Load.StreamErrors != 0 {
		problems = append(problems, fmt.Sprintf("%d SSE stream errors", report.Load.StreamErrors))
	}
	if result.err == nil {
		if report.Requests.Total == 0 {
			problems = append(problems, "no measured requests completed")
		}
		if report.Requests.Failed != 0 {
			problems = append(problems, fmt.Sprintf("%d of %d measured requests failed", report.Requests.Failed, report.Requests.Total))
		}
		for _, op := range report.Requests.Operations {
			if op.Attempted == 0 {
				problems = append(problems, "operation had no samples: "+op.Operation)
			}
		}
		if report.Load.NotificationsExpected == 0 {
			problems = append(problems, "no task assignment notifications were generated")
		}
		if report.Load.NotificationMismatchRecipients != 0 || report.Load.NotificationsReceived < report.Load.NotificationsExpected {
			problems = append(problems, fmt.Sprintf("notification delivery mismatch: expected %d, received %d across %d recipients", report.Load.NotificationsExpected, report.Load.NotificationsReceived, report.Load.NotificationMismatchRecipients))
		}
	}
	if len(problems) > 0 {
		report.Status = "failed"
		report.Passed = false
		report.Error = strings.Join(problems, "; ")
		return report, errors.New(report.Error)
	}
	report.Status = "passed"
	report.Passed = true
	report.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	return report, nil
}

func failReport(report *scaleReport, err error) (*scaleReport, error) {
	report.Status = "failed"
	report.Passed = false
	report.Error = err.Error()
	report.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	return report, err
}

func countProvisioned(accounts []account) int {
	count := 0
	for i := range accounts {
		if accounts[i].Token != "" {
			count++
		}
	}
	return count
}
