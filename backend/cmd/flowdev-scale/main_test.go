package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseConfigDefaultsAndRunID(t *testing.T) {
	cfg, err := parseConfig([]string{"-confirm-disposable", "-base-url", "https://flowdev.internal", "-admin-username", "root", "-admin-password", "secret", "-run-id", "demo_scale"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Accounts != 1000 || cfg.Concurrency != 200 || cfg.Projects != 10 || cfg.Duration != 60*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.RunID != "demo_scale" {
		t.Fatalf("run ID was not retained: %q", cfg.RunID)
	}
	generated, err := parseConfig([]string{"-confirm-disposable", "-base-url", "https://flowdev.internal", "-admin-username", "root", "-admin-password", "secret", "-run-id", ""})
	if err != nil {
		t.Fatal(err)
	}
	// An empty identifier must be replaced with a generated one before the run
	// starts so that accounts and projects remain unique in reused environments.
	if !runIDPattern.MatchString(generated.RunID) {
		t.Fatalf("generated invalid run ID %q", generated.RunID)
	}
}

func TestParseConfigProtectsCredentialsAndBounds(t *testing.T) {
	base := []string{"-confirm-disposable", "-admin-username", "root", "-admin-password", "secret"}
	if _, err := parseConfig([]string{"-base-url", "http://127.0.0.1:18081", "-admin-password", "secret"}); err == nil {
		t.Fatal("accepted a target without confirming it is disposable")
	}
	for _, url := range []string{"http://flowdev.example.com", "ftp://localhost", "https://user:pass@flowdev.example.com", "https://flowdev.example.com/?x=1", "not-a-url"} {
		args := append(append([]string{}, base...), "-base-url", url)
		if _, err := parseConfig(args); err == nil {
			t.Errorf("accepted unsafe target %q", url)
		}
	}
	for _, url := range []string{"http://127.0.0.1:18081", "http://localhost:18081", "https://flowdev.example.com"} {
		args := append(append([]string{}, base...), "-base-url", url)
		if _, err := parseConfig(args); err != nil {
			t.Errorf("rejected valid target %q: %v", url, err)
		}
	}
	invalid := [][]string{
		{"-base-url", "https://x.example", "-admin-username", "root"},
		{"-base-url", "https://x.example", "-admin-username", "root", "-admin-password", "secret", "-accounts", "1000", "-projects", "3"},
		{"-base-url", "https://x.example", "-admin-username", "root", "-admin-password", "secret", "-concurrency", "5", "-projects", "2", "-accounts", "20"},
		{"-base-url", "https://x.example", "-admin-username", "root", "-admin-password", "secret", "-run-id", "BAD ID"},
		{"-base-url", "https://x.example", "-admin-username", "root", "-admin-password", "secret", "-report", "."},
	}
	for _, args := range invalid {
		args = append([]string{"-confirm-disposable"}, args...)
		if _, err := parseConfig(args); err == nil {
			t.Errorf("accepted invalid arguments %q", args)
		}
	}
}

func TestSampleCollectorSeparatesStatusesAndPercentiles(t *testing.T) {
	c := newSampleCollector()
	for i := 1; i <= 100; i++ {
		c.record("get_task", 200, 200, time.Duration(i)*time.Millisecond, nil)
	}
	c.record("create_task", 201, 201, 20*time.Millisecond, nil)
	c.record("create_task", 201, 500, 700*time.Millisecond, errors.New("server error"))
	c.record("create_task", 201, 0, 300*time.Millisecond, errors.New("timeout"))
	report := c.summarize(2 * time.Second)
	if report.Total != 103 || report.Succeeded != 101 || report.Failed != 2 {
		t.Fatalf("unexpected totals: %+v", report)
	}
	if report.LatencyMS.P99 != 300 || report.LatencyMS.Max != 700 {
		t.Fatalf("unexpected latency summary: %+v", report.LatencyMS)
	}
	if report.SuccessPerSecond != 50.5 {
		t.Fatalf("unexpected throughput: %v", report.SuccessPerSecond)
	}
	var create *operationReport
	for i := range report.Operations {
		if report.Operations[i].Operation == "create_task" {
			create = &report.Operations[i]
		}
	}
	if create == nil || create.Failed != 2 || create.Succeeded != 1 || create.Statuses["http_500"] != 1 || create.Statuses["network_error"] != 1 {
		t.Fatalf("unexpected create operation summary: %+v", create)
	}
	empty := newSampleCollector().summarize(time.Second)
	if empty.Total != 0 || len(empty.Operations) != len(operationOrder) || empty.LatencyMS.Max != 0 {
		t.Fatalf("unexpected empty summary: %+v", empty)
	}
}

func TestValidateOperationResponse(t *testing.T) {
	if err := validateOperationResponse("create_task", 201, []byte(`{"id":"41"}`)); err != nil {
		t.Fatal(err)
	}
	if err := validateOperationResponse("list_notifications", 200, []byte(`{"items":[]}`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		op     string
		status int
		body   string
	}{
		{"create_task", 201, `{}`}, {"get_task", 201, `{"id":"41"}`}, {"get_task", 200, `{"id":""}`},
		{"get_history", 200, `{}`}, {"list_my_todo", 200, `{"items":null}`}, {"list_project_tasks", 200, `not-json`},
	} {
		if err := validateOperationResponse(tc.op, tc.status, []byte(tc.body)); err == nil {
			t.Errorf("accepted invalid %s response %s", tc.op, tc.body)
		}
	}
}

func TestAPIErrorSummaryTruncatesAndStripsControlCharacters(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"error": "validation_failed", "message": "问题\n" + strings.Repeat("长", 300)})
	got := apiErrorSummary(422, raw)
	if strings.ContainsAny(got, "\r\n") || len([]rune(got)) > 185 || !strings.HasPrefix(got, "HTTP 422 (validation_failed: 问题") {
		t.Fatalf("unexpected summary %q", got)
	}
}
