package auth

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedDiskAlert struct {
	kind, title, body string
}

func testDiskConfig() DiskMonitorConfig {
	return DiskMonitorConfig{Path: "/data/images", WarningPercent: 20, CriticalPercent: 10, Interval: time.Minute}
}

func TestLoadDiskMonitorConfigDefaultsAndOverrides(t *testing.T) {
	for _, name := range []string{"DISK_MONITOR_PATH", "IMAGE_STORAGE_DIR", "DISK_WARNING_PERCENT", "DISK_CRITICAL_PERCENT", "DISK_MONITOR_INTERVAL_SECONDS"} {
		t.Setenv(name, "")
	}
	config, err := LoadDiskMonitorConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Path != filepath.Clean("./data/images") || config.WarningPercent != 20 || config.CriticalPercent != 10 || config.Interval != time.Minute {
		t.Fatalf("unexpected defaults: %+v", config)
	}

	t.Setenv("IMAGE_STORAGE_DIR", "/srv/images")
	t.Setenv("DISK_WARNING_PERCENT", "25.5")
	t.Setenv("DISK_CRITICAL_PERCENT", "8")
	t.Setenv("DISK_MONITOR_INTERVAL_SECONDS", "30")
	config, err = LoadDiskMonitorConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Path != filepath.Clean("/srv/images") || config.WarningPercent != 25.5 || config.CriticalPercent != 8 || config.Interval != 30*time.Second {
		t.Fatalf("unexpected overrides: %+v", config)
	}

	t.Setenv("DISK_MONITOR_PATH", "/var/lib/flowdev-data")
	config, err = LoadDiskMonitorConfig()
	if err != nil || config.Path != filepath.Clean("/var/lib/flowdev-data") {
		t.Fatalf("explicit path was not preferred: %+v %v", config, err)
	}
}

func TestLoadDiskMonitorConfigRejectsInvalidSettings(t *testing.T) {
	cases := map[string]map[string]string{
		"warning zero":         {"DISK_WARNING_PERCENT": "0"},
		"warning over 100":     {"DISK_WARNING_PERCENT": "100.1"},
		"warning not number":   {"DISK_WARNING_PERCENT": "low"},
		"critical zero":        {"DISK_CRITICAL_PERCENT": "0"},
		"critical not number":  {"DISK_CRITICAL_PERCENT": "ten"},
		"thresholds equal":     {"DISK_WARNING_PERCENT": "10", "DISK_CRITICAL_PERCENT": "10"},
		"critical above warn":  {"DISK_WARNING_PERCENT": "10", "DISK_CRITICAL_PERCENT": "20"},
		"interval zero":        {"DISK_MONITOR_INTERVAL_SECONDS": "0"},
		"interval too long":    {"DISK_MONITOR_INTERVAL_SECONDS": "86401"},
		"interval not integer": {"DISK_MONITOR_INTERVAL_SECONDS": "1.5"},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			for _, key := range []string{"DISK_MONITOR_PATH", "IMAGE_STORAGE_DIR", "DISK_WARNING_PERCENT", "DISK_CRITICAL_PERCENT", "DISK_MONITOR_INTERVAL_SECONDS"} {
				t.Setenv(key, "")
			}
			for key, value := range values {
				t.Setenv(key, value)
			}
			if _, err := LoadDiskMonitorConfig(); err == nil {
				t.Fatal("invalid configuration was accepted")
			}
		})
	}
}

func TestDiskMonitorConfigValidation(t *testing.T) {
	valid := testDiskConfig()
	if err := valid.validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	invalid := []DiskMonitorConfig{
		{Path: " ", WarningPercent: 20, CriticalPercent: 10, Interval: time.Minute},
		{Path: "/data", WarningPercent: math.NaN(), CriticalPercent: 10, Interval: time.Minute},
		{Path: "/data", WarningPercent: math.Inf(1), CriticalPercent: 10, Interval: time.Minute},
		{Path: "/data", WarningPercent: 100.1, CriticalPercent: 10, Interval: time.Minute},
		{Path: "/data", WarningPercent: 20, CriticalPercent: -1, Interval: time.Minute},
		{Path: "/data", WarningPercent: 20, CriticalPercent: 20, Interval: time.Minute},
		{Path: "/data", WarningPercent: 20, CriticalPercent: 10, Interval: 0},
	}
	for index, config := range invalid {
		if err := config.validate(); err == nil {
			t.Errorf("case %d accepted: %+v", index, config)
		}
	}
}

func TestClassifyDiskSpaceThresholds(t *testing.T) {
	config := testDiskConfig()
	cases := []struct {
		available, total uint64
		want             diskSpaceLevel
	}{
		{250, 1000, diskSpaceHealthy},
		{200, 1000, diskSpaceHealthy},
		{199, 1000, diskSpaceWarning},
		{101, 1000, diskSpaceWarning},
		{100, 1000, diskSpaceWarning},
		{99, 1000, diskSpaceCritical},
		{0, 1000, diskSpaceCritical},
		{0, 0, diskSpaceUnknown},
		{1001, 1000, diskSpaceHealthy},
	}
	for _, tc := range cases {
		if got := classifyDiskSpace(tc.available, tc.total, config); got != tc.want {
			t.Errorf("classify(%d,%d)=%s, want %s", tc.available, tc.total, got, tc.want)
		}
	}
}

func TestDiskMonitorAlertsOnTransitionsWithoutRepeating(t *testing.T) {
	config := testDiskConfig()
	available := uint64(250)
	var alerts []capturedDiskAlert
	var logs []string
	monitor := newDiskMonitor(config,
		func(_ context.Context, kind, title, body string) ([]string, error) {
			alerts = append(alerts, capturedDiskAlert{kind: kind, title: title, body: body})
			return []string{"admin"}, nil
		},
		func(path string) (uint64, uint64, error) {
			if path != config.Path {
				t.Fatalf("unexpected probe path %q", path)
			}
			return available, 1000, nil
		},
		func(format string, args ...any) { logs = append(logs, format) },
	)
	check := func(value uint64) {
		t.Helper()
		available = value
		monitor.check(context.Background())
	}

	check(250)
	check(199) // first warning
	check(150) // still warning: no duplicate
	if len(alerts) != 1 || alerts[0].kind != "system.disk_low" || alerts[0].title != "磁盘空间不足" {
		t.Fatalf("warning alerts: %+v", alerts)
	}
	if !strings.Contains(alerts[0].body, "/data/images") || !strings.Contains(alerts[0].body, "19.9%") || !strings.Contains(alerts[0].body, "20.0%") {
		t.Fatalf("warning body lacks context: %q", alerts[0].body)
	}

	check(99) // escalates to critical
	check(50) // still critical: no duplicate
	if len(alerts) != 2 || alerts[1].kind != "system.disk_critical" || alerts[1].title != "磁盘空间严重不足" {
		t.Fatalf("critical alerts: %+v", alerts)
	}
	if !strings.Contains(alerts[1].body, "9.9%") || !strings.Contains(alerts[1].body, "10.0%") {
		t.Fatalf("critical body lacks thresholds: %q", alerts[1].body)
	}

	check(150) // partial recovery to warning: no alert
	check(250) // fully recovered: no alert
	check(199) // another warning episode
	if len(alerts) != 3 || alerts[2].kind != "system.disk_low" {
		t.Fatalf("alerts after recovery: %+v", alerts)
	}
	joined := strings.Join(logs, "\n")
	for _, fragment := range []string{"disk space alert delivered", "disk space improved", "disk space recovered"} {
		if !strings.Contains(joined, fragment) {
			t.Errorf("missing log %q in %q", fragment, joined)
		}
	}
}

func TestDiskMonitorRetriesFailedDeliveryAndMissingAdmins(t *testing.T) {
	config := testDiskConfig()
	available := uint64(250)
	var attempts int
	var fail bool
	var noAdmin bool
	monitor := newDiskMonitor(config,
		func(context.Context, string, string, string) ([]string, error) {
			attempts++
			if fail {
				return nil, errors.New("database unavailable")
			}
			if noAdmin {
				return nil, nil
			}
			return []string{"admin"}, nil
		},
		func(string) (uint64, uint64, error) { return available, 1000, nil },
		func(string, ...any) {},
	)

	available = 150
	fail = true
	monitor.check(context.Background())
	if monitor.level != diskSpaceUnknown || attempts != 1 {
		t.Fatalf("failed delivery advanced state: level=%s attempts=%d", monitor.level, attempts)
	}
	fail = false
	monitor.check(context.Background())
	if monitor.level != diskSpaceWarning || attempts != 2 {
		t.Fatalf("warning was not retried: level=%s attempts=%d", monitor.level, attempts)
	}
	monitor.check(context.Background())
	if attempts != 2 {
		t.Fatalf("warning repeated while still below threshold: %d", attempts)
	}

	available = 50
	noAdmin = true
	monitor.check(context.Background())
	if monitor.level != diskSpaceWarning || attempts != 3 {
		t.Fatalf("missing admin advanced state: level=%s attempts=%d", monitor.level, attempts)
	}
	noAdmin = false
	monitor.check(context.Background())
	if monitor.level != diskSpaceCritical || attempts != 4 {
		t.Fatalf("critical alert was not retried: level=%s attempts=%d", monitor.level, attempts)
	}
}

func TestDiskMonitorProbeErrorsKeepLastState(t *testing.T) {
	config := testDiskConfig()
	available := uint64(150)
	var probeErr error
	deliveries := 0
	monitor := newDiskMonitor(config,
		func(context.Context, string, string, string) ([]string, error) {
			deliveries++
			return []string{"admin"}, nil
		},
		func(string) (uint64, uint64, error) { return available, 1000, probeErr },
		func(string, ...any) {},
	)
	monitor.check(context.Background())
	if monitor.level != diskSpaceWarning || deliveries != 1 {
		t.Fatalf("initial alert: level=%s deliveries=%d", monitor.level, deliveries)
	}
	probeErr = errors.New("permission denied")
	monitor.check(context.Background())
	if monitor.level != diskSpaceWarning || deliveries != 1 {
		t.Fatalf("probe error changed state: level=%s deliveries=%d", monitor.level, deliveries)
	}
	probeErr = nil
	available = 50
	monitor.check(context.Background())
	if monitor.level != diskSpaceCritical || deliveries != 2 {
		t.Fatalf("alert after probe recovery: level=%s deliveries=%d", monitor.level, deliveries)
	}
}

func TestDiskMonitorRunStopsOnCancellation(t *testing.T) {
	config := testDiskConfig()
	config.Interval = time.Hour // cancellation, not a second tick, must stop the loop
	probed := make(chan struct{})
	var once sync.Once
	monitor := newDiskMonitor(config,
		func(context.Context, string, string, string) ([]string, error) { return []string{"admin"}, nil },
		func(string) (uint64, uint64, error) {
			once.Do(func() { close(probed) })
			return 250, 1000, nil
		},
		func(string, ...any) {},
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.run(ctx)
	}()
	select {
	case <-probed:
	case <-time.After(2 * time.Second):
		t.Fatal("disk monitor did not perform its initial check")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("disk monitor did not stop after cancellation")
	}
}

func TestReadDiskSpaceCurrentFilesystem(t *testing.T) {
	available, total, err := readDiskSpace(".")
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || available > total {
		t.Fatalf("invalid disk usage: available=%d total=%d", available, total)
	}
}
