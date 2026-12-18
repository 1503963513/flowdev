package auth

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDiskWarningPercent  = 20.0
	defaultDiskCriticalPercent = 10.0
	defaultDiskCheckInterval   = time.Minute
)

// DiskAlertNotifier matches Postgres.NotifySystemAdmins, so the monitor can be
// tested without a database while production uses durable admin inbox delivery.
type DiskAlertNotifier func(context.Context, string, string, string) ([]string, error)

type diskSpaceProbe func(string) (availableBytes, totalBytes uint64, err error)

// DiskMonitorConfig controls which filesystem is watched and when alerts fire.
// Percentages describe available space as a share of total capacity.
type DiskMonitorConfig struct {
	Path            string
	WarningPercent  float64
	CriticalPercent float64
	Interval        time.Duration
}

type diskSpaceLevel int

const (
	diskSpaceUnknown diskSpaceLevel = iota
	diskSpaceHealthy
	diskSpaceWarning
	diskSpaceCritical
)

func (s diskSpaceLevel) String() string {
	switch s {
	case diskSpaceHealthy:
		return "healthy"
	case diskSpaceWarning:
		return "warning"
	case diskSpaceCritical:
		return "critical"
	default:
		return "unknown"
	}
}

type diskMonitor struct {
	config DiskMonitorConfig
	probe  diskSpaceProbe
	notify DiskAlertNotifier
	logf   func(string, ...any)
	level  diskSpaceLevel
}

// LoadDiskMonitorConfig reads optional disk-monitor settings. The watched
// filesystem defaults to the image volume, the persistent application data
// mount in Compose. Invalid values stop startup instead of silently applying
// different alert thresholds.
func LoadDiskMonitorConfig() (DiskMonitorConfig, error) {
	path := strings.TrimSpace(os.Getenv("DISK_MONITOR_PATH"))
	if path == "" {
		path = strings.TrimSpace(os.Getenv("IMAGE_STORAGE_DIR"))
	}
	if path == "" {
		path = "./data/images"
	}
	warning, err := diskPercentEnv("DISK_WARNING_PERCENT", defaultDiskWarningPercent)
	if err != nil {
		return DiskMonitorConfig{}, err
	}
	critical, err := diskPercentEnv("DISK_CRITICAL_PERCENT", defaultDiskCriticalPercent)
	if err != nil {
		return DiskMonitorConfig{}, err
	}
	interval, err := diskIntervalEnv("DISK_MONITOR_INTERVAL_SECONDS")
	if err != nil {
		return DiskMonitorConfig{}, err
	}
	config := DiskMonitorConfig{
		Path:            filepath.Clean(path),
		WarningPercent:  warning,
		CriticalPercent: critical,
		Interval:        interval,
	}
	if err = config.validate(); err != nil {
		return DiskMonitorConfig{}, err
	}
	return config, nil
}

func diskPercentEnv(name string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 || value > 100 {
		return 0, fmt.Errorf("%s must be a number greater than 0 and not greater than 100", name)
	}
	return value, nil
}

func diskIntervalEnv(name string) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultDiskCheckInterval, nil
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 || seconds > 86400 {
		return 0, fmt.Errorf("%s must be an integer between 1 and 86400", name)
	}
	return time.Duration(seconds) * time.Second, nil
}

func (c DiskMonitorConfig) validate() error {
	if strings.TrimSpace(c.Path) == "" {
		return errors.New("disk monitor path is required")
	}
	if math.IsNaN(c.WarningPercent) || math.IsInf(c.WarningPercent, 0) || c.WarningPercent <= 0 || c.WarningPercent > 100 {
		return errors.New("disk warning percentage must be greater than 0 and not greater than 100")
	}
	if math.IsNaN(c.CriticalPercent) || math.IsInf(c.CriticalPercent, 0) || c.CriticalPercent <= 0 || c.CriticalPercent > 100 {
		return errors.New("disk critical percentage must be greater than 0 and not greater than 100")
	}
	if c.CriticalPercent >= c.WarningPercent {
		return errors.New("disk critical percentage must be lower than warning percentage")
	}
	if c.Interval <= 0 {
		return errors.New("disk monitor interval must be positive")
	}
	return nil
}

func diskAvailablePercent(available, total uint64) float64 {
	if total == 0 {
		return 0
	}
	if available > total {
		available = total
	}
	return float64(available) / float64(total) * 100
}

func classifyDiskSpace(available, total uint64, config DiskMonitorConfig) diskSpaceLevel {
	if total == 0 {
		return diskSpaceUnknown
	}
	percent := diskAvailablePercent(available, total)
	if percent < config.CriticalPercent {
		return diskSpaceCritical
	}
	if percent < config.WarningPercent {
		return diskSpaceWarning
	}
	return diskSpaceHealthy
}

func newDiskMonitor(config DiskMonitorConfig, notify DiskAlertNotifier, probe diskSpaceProbe, logf func(string, ...any)) *diskMonitor {
	if probe == nil {
		probe = readDiskSpace
	}
	if notify == nil {
		notify = func(context.Context, string, string, string) ([]string, error) {
			return nil, errors.New("disk alert notifier is not configured")
		}
	}
	if logf == nil {
		logf = log.Printf
	}
	return &diskMonitor{config: config, probe: probe, notify: notify, logf: logf}
}

// RunDiskMonitor checks the configured filesystem immediately and then at the
// configured interval until the process context is cancelled. Crossing a
// threshold creates one admin inbox message; staying below it does not repeat
// the alert. Delivery failures are retried on the next check.
func (s *Postgres) RunDiskMonitor(ctx context.Context, config DiskMonitorConfig) {
	if err := config.validate(); err != nil {
		log.Printf("disk monitor disabled: %v", err)
		return
	}
	monitor := newDiskMonitor(config, s.NotifySystemAdmins, nil, nil)
	monitor.run(ctx)
}

func (m *diskMonitor) run(ctx context.Context) {
	m.check(ctx)
	ticker := time.NewTicker(m.config.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.check(ctx)
		}
	}
}

func (m *diskMonitor) check(ctx context.Context) {
	available, total, err := m.probe(m.config.Path)
	if err != nil {
		m.logf("disk space check failed: path=%q error=%v", m.config.Path, err)
		return
	}
	if total == 0 {
		m.logf("disk space check failed: path=%q error=filesystem reports zero capacity", m.config.Path)
		return
	}
	if available > total {
		available = total
	}
	percent := diskAvailablePercent(available, total)
	level := classifyDiskSpace(available, total, m.config)
	switch level {
	case diskSpaceHealthy:
		if m.level > diskSpaceHealthy {
			m.logf("disk space recovered: path=%q available=%.1f%% total_bytes=%d available_bytes=%d", m.config.Path, percent, total, available)
		}
		m.level = diskSpaceHealthy
	case diskSpaceWarning, diskSpaceCritical:
		// A partial recovery from critical to warning lowers the active level
		// without sending a new alert, so another drop can alert again.
		if level <= m.level {
			if level < m.level {
				m.level = level
				m.logf("disk space improved: path=%q level=%s available=%.1f%% total_bytes=%d available_bytes=%d", m.config.Path, level, percent, total, available)
			}
			return
		}
		if err := m.deliver(ctx, level, percent, available, total); err != nil {
			m.logf("disk space alert delivery failed: path=%q level=%s available=%.1f%% error=%v", m.config.Path, level, percent, err)
			return
		}
		m.level = level
	default:
		m.logf("disk space check failed: path=%q error=invalid filesystem capacity", m.config.Path)
	}
}

func (m *diskMonitor) deliver(ctx context.Context, level diskSpaceLevel, percent float64, available, total uint64) error {
	kind := "system.disk_low"
	title := "磁盘空间不足"
	threshold := m.config.WarningPercent
	if level == diskSpaceCritical {
		kind = "system.disk_critical"
		title = "磁盘空间严重不足"
		threshold = m.config.CriticalPercent
	}
	body := fmt.Sprintf("存储路径 %s 可用空间为 %.1f%%，低于 %.1f%% 的告警阈值。请及时清理磁盘或扩容。", m.config.Path, percent, threshold)
	recipients, err := m.notify(ctx, kind, title, body)
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return errors.New("no active system administrator received the alert")
	}
	m.logf("disk space alert delivered: path=%q level=%s available=%.1f%% threshold=%.1f%% total_bytes=%d available_bytes=%d recipients=%d", m.config.Path, level, percent, threshold, total, available, len(recipients))
	return nil
}
