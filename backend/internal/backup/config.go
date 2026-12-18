package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	defaultTimezone  = "Asia/Shanghai"
	defaultRetention = 4
)

// Config contains operational settings for the backup worker and CLI. Secrets
// themselves are never held in Config: only the path to the encryption key is.
type Config struct {
	DatabaseURL string
	ImageDir    string
	BackupDir   string
	StagingDir  string
	KeyFile     string
	Location    *time.Location
	Weekday     time.Weekday
	Hour        int
	Minute      int
	Retention   int
	PgDump      string
	PgRestore   string
}

// LoadConfig reads configuration from getenv. It validates values that affect
// scheduling, retention or key separation up front instead of at backup time.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := Config{
		DatabaseURL: strings.TrimSpace(getenv("DATABASE_URL")),
		ImageDir:    firstNonEmpty(getenv("IMAGE_STORAGE_DIR"), filepath.Join(".", "data", "images")),
		BackupDir:   firstNonEmpty(getenv("BACKUP_DIR"), filepath.Join(".", "data", "backups")),
		StagingDir:  firstNonEmpty(getenv("BACKUP_STAGING_DIR"), filepath.Join(os.TempDir(), "flowdev-backup")),
		KeyFile:     strings.TrimSpace(getenv("BACKUP_ENCRYPTION_KEY_FILE")),
		PgDump:      firstNonEmpty(getenv("PG_DUMP"), "pg_dump"),
		PgRestore:   firstNonEmpty(getenv("PG_RESTORE"), "pg_restore"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if cfg.KeyFile == "" {
		return Config{}, errors.New("BACKUP_ENCRYPTION_KEY_FILE is required")
	}
	zone := firstNonEmpty(getenv("BACKUP_TIMEZONE"), defaultTimezone)
	location, err := time.LoadLocation(zone)
	if err != nil {
		return Config{}, fmt.Errorf("BACKUP_TIMEZONE is invalid: %w", err)
	}
	cfg.Location = location
	weekdayRaw := firstNonEmpty(getenv("BACKUP_WEEKDAY"), "0")
	weekday, err := strconv.Atoi(weekdayRaw)
	if err != nil || weekday < 0 || weekday > 6 {
		return Config{}, errors.New("BACKUP_WEEKDAY must be an integer from 0 (Sunday) through 6 (Saturday)")
	}
	cfg.Weekday = time.Weekday(weekday)
	clock := firstNonEmpty(getenv("BACKUP_TIME"), "02:00")
	hour, minute, err := parseClock(clock)
	if err != nil {
		return Config{}, err
	}
	cfg.Hour, cfg.Minute = hour, minute
	retentionRaw := firstNonEmpty(getenv("BACKUP_RETENTION_COUNT"), strconv.Itoa(defaultRetention))
	retention, err := strconv.Atoi(retentionRaw)
	if err != nil || retention < 1 || retention > 1000 {
		return Config{}, errors.New("BACKUP_RETENTION_COUNT must be an integer from 1 through 1000")
	}
	cfg.Retention = retention
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"IMAGE_STORAGE_DIR", &cfg.ImageDir},
		{"BACKUP_DIR", &cfg.BackupDir},
		{"BACKUP_STAGING_DIR", &cfg.StagingDir},
		{"BACKUP_ENCRYPTION_KEY_FILE", &cfg.KeyFile},
	} {
		if strings.TrimSpace(*field.value) == "" {
			return Config{}, fmt.Errorf("%s is required", field.name)
		}
		cleaned, absErr := filepath.Abs(filepath.Clean(*field.value))
		if absErr != nil {
			return Config{}, fmt.Errorf("%s is invalid", field.name)
		}
		*field.value = cleaned
	}
	if pathWithin(cfg.KeyFile, cfg.BackupDir) {
		return Config{}, errors.New("encryption key file must be stored separately from BACKUP_DIR")
	}
	if cfg.BackupDir == cfg.StagingDir || pathWithin(cfg.StagingDir, cfg.BackupDir) || pathWithin(cfg.BackupDir, cfg.StagingDir) {
		return Config{}, errors.New("BACKUP_STAGING_DIR must be separate from BACKUP_DIR")
	}
	if pathWithin(cfg.BackupDir, cfg.ImageDir) || pathWithin(cfg.ImageDir, cfg.BackupDir) {
		return Config{}, errors.New("BACKUP_DIR must be separate from IMAGE_STORAGE_DIR")
	}
	return cfg, nil
}

func firstNonEmpty(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}

func parseClock(raw string) (int, int, error) {
	pieces := strings.Split(strings.TrimSpace(raw), ":")
	if len(pieces) != 2 || len(pieces[0]) != 2 || len(pieces[1]) != 2 {
		return 0, 0, errors.New("BACKUP_TIME must use 24-hour HH:MM format")
	}
	hour, hourErr := strconv.Atoi(pieces[0])
	minute, minuteErr := strconv.Atoi(pieces[1])
	if hourErr != nil || minuteErr != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, errors.New("BACKUP_TIME must use 24-hour HH:MM format")
	}
	return hour, minute, nil
}

// pathWithin reports whether path is directory itself or lies beneath it. Both
// paths are expected to be absolute and cleaned.
func pathWithin(path, directory string) bool {
	relative, err := filepath.Rel(directory, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
