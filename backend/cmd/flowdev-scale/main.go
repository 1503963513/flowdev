package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type config struct {
	ConfirmDisposable   bool
	BaseURL             string
	AdminUsername       string
	AdminPassword       string
	AdminNewPassword    string
	Accounts            int
	Projects            int
	Concurrency         int
	SeedTasksPerProject int
	Duration            time.Duration
	ThinkTime           time.Duration
	RequestTimeout      time.Duration
	SetupTimeout        time.Duration
	DrainTimeout        time.Duration
	RunID               string
	ReportPath          string
}

var runIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{3,40}$`)

func parseConfig(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("flowdev-scale", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&cfg.ConfirmDisposable, "confirm-disposable", false, "confirm that the target is an isolated disposable environment")
	fs.StringVar(&cfg.BaseURL, "base-url", "", "target server URL; non-loopback targets must use HTTPS")
	fs.StringVar(&cfg.AdminUsername, "admin-username", "scale_admin", "existing system administrator username")
	fs.StringVar(&cfg.AdminPassword, "admin-password", os.Getenv("FLOWDEV_SCALE_ADMIN_PASSWORD"), "administrator password; prefer FLOWDEV_SCALE_ADMIN_PASSWORD")
	fs.StringVar(&cfg.AdminNewPassword, "admin-new-password", os.Getenv("FLOWDEV_SCALE_ADMIN_NEW_PASSWORD"), "replacement password when the administrator must change the initial password")
	fs.IntVar(&cfg.Accounts, "accounts", 1000, "number of test accounts to create and provision")
	fs.IntVar(&cfg.Projects, "projects", 10, "number of test projects")
	fs.IntVar(&cfg.Concurrency, "concurrency", 200, "simultaneous online users and REST workers")
	fs.IntVar(&cfg.SeedTasksPerProject, "seed-tasks", 100, "tasks created per project before measurement")
	fs.DurationVar(&cfg.Duration, "duration", 60*time.Second, "measurement window")
	fs.DurationVar(&cfg.ThinkTime, "think-time", 250*time.Millisecond, "pause after each completed REST request per user")
	fs.DurationVar(&cfg.RequestTimeout, "request-timeout", 10*time.Second, "timeout for each measured request or stream handshake")
	fs.DurationVar(&cfg.SetupTimeout, "setup-timeout", 5*time.Minute, "timeout for setup operations, including bulk import")
	fs.DurationVar(&cfg.DrainTimeout, "drain-timeout", 15*time.Second, "wait for notifications after stopping REST traffic")
	fs.StringVar(&cfg.RunID, "run-id", "", "lowercase identifier for generated accounts and projects")
	fs.StringVar(&cfg.ReportPath, "report", "", "write the JSON report to this path")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() != 0 {
		return cfg, errors.New("unexpected positional arguments")
	}
	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (cfg *config) validate() error {
	if !cfg.ConfirmDisposable {
		return errors.New("-confirm-disposable is required; the test creates persistent accounts, projects, and tasks")
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("base-url must be an http(s) URL without credentials, query, or fragment")
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !loopback {
		return errors.New("base-url must use HTTPS unless the target is loopback; test credentials must not cross a network in plaintext")
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if strings.TrimSpace(cfg.AdminUsername) == "" || cfg.AdminPassword == "" {
		return errors.New("admin-username and admin-password are required")
	}
	if cfg.Accounts < 1 || cfg.Accounts > 5000 {
		return errors.New("accounts must be between 1 and 5000")
	}
	if cfg.Projects < 1 || cfg.Projects > cfg.Accounts || cfg.Accounts%cfg.Projects != 0 {
		return errors.New("accounts must be divisible by projects")
	}
	if cfg.Concurrency < 1 || cfg.Concurrency > 500 {
		return errors.New("concurrency must be between 1 and 500")
	}
	if cfg.Concurrency%cfg.Projects != 0 || cfg.Concurrency > cfg.Accounts {
		return errors.New("concurrency must be divisible by projects and no greater than accounts")
	}
	if cfg.Concurrency/cfg.Projects < 2 {
		return errors.New("each project needs at least two simultaneous users so task assignments target another online member")
	}
	membersPerProject := cfg.Accounts / cfg.Projects
	if cfg.Concurrency/cfg.Projects > membersPerProject {
		return errors.New("each project must have at least one member per online user")
	}
	if cfg.SeedTasksPerProject < 1 || cfg.SeedTasksPerProject > 10000 {
		return errors.New("seed-tasks must be between 1 and 10000")
	}
	if cfg.Duration < time.Second || cfg.Duration > 24*time.Hour {
		return errors.New("duration must be between 1s and 24h")
	}
	if cfg.ThinkTime < 0 || cfg.RequestTimeout < time.Second || cfg.SetupTimeout < 5*time.Second || cfg.DrainTimeout < time.Second {
		return errors.New("think-time must be nonnegative and request/setup/drain timeouts must be positive")
	}
	if cfg.RunID == "" {
		cfg.RunID = newRunID()
	}
	if !runIDPattern.MatchString(cfg.RunID) {
		return errors.New("run-id must be 4-41 lowercase letters, digits, underscores, or hyphens")
	}
	if cfg.ReportPath != "" {
		clean := filepath.Clean(cfg.ReportPath)
		if clean == "." || clean == string(filepath.Separator) {
			return errors.New("report must name a file")
		}
	}
	return nil
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "flowdev-scale:", err)
		os.Exit(2)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	report, err := runScale(ctx, cfg)
	if report != nil && cfg.ReportPath != "" {
		if writeErr := writeReport(cfg.ReportPath, report); writeErr != nil {
			fmt.Fprintln(os.Stderr, "flowdev-scale: write report:", writeErr)
			if err == nil {
				err = writeErr
			}
		}
	}
	if report != nil {
		printTextReport(os.Stdout, report)
	}
	if err != nil {
		if report == nil || !report.Passed {
			fmt.Fprintln(os.Stderr, "flowdev-scale: FAILED:", err)
		}
		os.Exit(1)
	}
}

func writeReport(path string, report *scaleReport) error {
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func printTextReport(w io.Writer, r *scaleReport) {
	fmt.Fprintf(w, "FlowDev scale verification: %s\n", r.Status)
	fmt.Fprintf(w, "Run: %s  target: %s\n", r.RunID, r.Target)
	fmt.Fprintf(w, "Provisioned accounts: %d/%d  projects: %d  seeded tasks: %d\n", r.Setup.AccountsProvisioned, r.Setup.AccountsRequested, r.Setup.ProjectsCreated, r.Setup.TasksSeeded)
	fmt.Fprintf(w, "Import: %.2fs  provisioning: %.2fs  seeding: %.2fs\n", r.Setup.ImportSeconds, r.Setup.ProvisionSeconds, r.Setup.SeedSeconds)
	fmt.Fprintf(w, "Online SSE sessions: %d/%d (peak %d, stream errors %d)\n", r.Load.StreamsConnectedInitial, r.Load.OnlineRequested, r.Load.StreamsPeak, r.Load.StreamErrors)
	fmt.Fprintf(w, "Notifications: expected %d, received %d, mismatched recipients %d\n", r.Load.NotificationsExpected, r.Load.NotificationsReceived, r.Load.NotificationMismatchRecipients)
	fmt.Fprintf(w, "Requests: %d total, %d succeeded, %d failed; %.2f req/s over %.2fs\n", r.Requests.Total, r.Requests.Succeeded, r.Requests.Failed, r.Requests.SuccessPerSecond, r.Requests.MeasuredSeconds)
	fmt.Fprintf(w, "Latency ms: p50 %.2f  p95 %.2f  p99 %.2f  max %.2f\n", r.Requests.LatencyMS.P50, r.Requests.LatencyMS.P95, r.Requests.LatencyMS.P99, r.Requests.LatencyMS.Max)
	for _, op := range r.Requests.Operations {
		fmt.Fprintf(w, "  %-24s %7d ok  %4d failed  p95 %.2f ms  p99 %.2f ms\n", op.Operation, op.Succeeded, op.Failed, op.LatencyMS.P95, op.LatencyMS.P99)
	}
	if r.Error != "" {
		fmt.Fprintf(w, "Error: %s\n", r.Error)
	}
}
