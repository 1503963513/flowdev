package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func configEnv(t *testing.T, overrides map[string]string) func(string) string {
	t.Helper()
	root := t.TempDir()
	values := map[string]string{
		"DATABASE_URL":               "postgres://flowdev:secret@example/flowdev?sslmode=disable",
		"IMAGE_STORAGE_DIR":          filepath.Join(root, "images"),
		"BACKUP_DIR":                 filepath.Join(root, "offsite"),
		"BACKUP_STAGING_DIR":         filepath.Join(root, "staging"),
		"BACKUP_ENCRYPTION_KEY_FILE": filepath.Join(root, "secrets", "backup.key"),
	}
	for key, value := range overrides {
		values[key] = value
	}
	return func(name string) string { return values[name] }
}

func TestLoadConfigDefaultsAndExplicitSchedule(t *testing.T) {
	cfg, err := LoadConfig(configEnv(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retention != 4 || cfg.Weekday != time.Sunday || cfg.Hour != 2 || cfg.Minute != 0 || cfg.Location.String() != "Asia/Shanghai" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	cfg, err = LoadConfig(configEnv(t, map[string]string{
		"BACKUP_RETENTION_COUNT": "6", "BACKUP_WEEKDAY": "3", "BACKUP_TIME": "23:45", "BACKUP_TIMEZONE": "America/New_York",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retention != 6 || cfg.Weekday != time.Wednesday || cfg.Hour != 23 || cfg.Minute != 45 || cfg.Location.String() != "America/New_York" {
		t.Fatalf("explicit config not applied: %+v", cfg)
	}
}

func TestLoadConfigRejectsUnsafeOrInvalidSettings(t *testing.T) {
	cases := map[string]map[string]string{
		"missing database": {"DATABASE_URL": ""},
		"missing key":      {"BACKUP_ENCRYPTION_KEY_FILE": ""},
		"bad zone":         {"BACKUP_TIMEZONE": "Mars/Olympus"},
		"bad weekday":      {"BACKUP_WEEKDAY": "7"},
		"bad clock":        {"BACKUP_TIME": "2:00"},
		"bad retention":    {"BACKUP_RETENTION_COUNT": "0"},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadConfig(configEnv(t, overrides)); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
	root := t.TempDir()
	for name, overrides := range map[string]map[string]string{
		"key inside backup dir": {"BACKUP_DIR": filepath.Join(root, "offsite"), "BACKUP_ENCRYPTION_KEY_FILE": filepath.Join(root, "offsite", "backup.key")},
		"staging inside backup": {"BACKUP_DIR": filepath.Join(root, "offsite"), "BACKUP_STAGING_DIR": filepath.Join(root, "offsite", "stage")},
		"backup is image dir":   {"IMAGE_STORAGE_DIR": filepath.Join(root, "data"), "BACKUP_DIR": filepath.Join(root, "data")},
		"backup inside images":  {"IMAGE_STORAGE_DIR": filepath.Join(root, "data"), "BACKUP_DIR": filepath.Join(root, "data", "backups")},
		"images inside backup":  {"IMAGE_STORAGE_DIR": filepath.Join(root, "data", "images"), "BACKUP_DIR": filepath.Join(root, "data")},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadConfig(configEnv(t, overrides)); err == nil {
				t.Fatal("unsafe directory separation accepted")
			}
		})
	}
}

func TestNextWeeklyRunUsesConfiguredTimezoneAndSkipsPastSlot(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Location: zone, Weekday: time.Sunday, Hour: 2, Minute: 0}
	before := time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC) // Sunday 01:00 in Shanghai
	next, err := NextWeeklyRun(before, cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 19, 18, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("next=%s want=%s", next, want)
	}
	atSlot, err := NextWeeklyRun(want, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !atSlot.Equal(want.AddDate(0, 0, 7)) {
		t.Fatalf("exact slot was reused instead of next week: %s", atSlot)
	}
}

func TestNextWeeklyRunHandlesDSTGap(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Location: zone, Weekday: time.Sunday, Hour: 2, Minute: 30}
	before := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	next, err := NextWeeklyRun(before, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// 2026-03-08 02:30 does not exist in New York; skip it rather than running at a shifted instant.
	if next.Weekday() != time.Sunday || next.Hour() != 2 || next.Minute() != 30 || next.Day() != 15 {
		t.Fatalf("unexpected DST gap result: %s", next)
	}
}

func TestRetentionKeepsNewestRecognizedArchivesOnly(t *testing.T) {
	directory := t.TempDir()
	names := make([]string, 0)
	for index := 0; index < 6; index++ {
		name, err := ArchiveName(time.Date(2026, 12, 1+index, 2, 0, 0, index, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
		if err := os.WriteFile(filepath.Join(directory, name), []byte("archive"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := []string{"notes.txt", "flowdev-backup-not-a-date.fdb", ".partial-123.tmp"}
	for _, name := range unrelated {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := pruneArchives(directory, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 || removed[0] != names[1] || removed[1] != names[0] {
		t.Fatalf("unexpected removed archives: %v", removed)
	}
	remaining, err := listArchives(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 4 || remaining[0] != names[5] || remaining[3] != names[2] {
		t.Fatalf("unexpected retained archives: %v", remaining)
	}
	for _, name := range unrelated {
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatalf("unrelated file %s was removed: %v", name, err)
		}
	}
}

func TestArchiveNameUsesSortableUTCAndRandomSuffix(t *testing.T) {
	when := time.Date(2026, 12, 18, 12, 30, 45, 123456789, time.FixedZone("offset", 8*3600))
	first, err := ArchiveName(when)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ArchiveName(when)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveNamePattern.MatchString(first) || !archiveNamePattern.MatchString(second) {
		t.Fatalf("unexpected archive names: %s %s", first, second)
	}
	if !strings.Contains(first, "20261218T043045.123456789Z") {
		t.Fatalf("archive name is not UTC nanosecond timestamp: %s", first)
	}
	if first == second {
		t.Fatal("same-instant archives collided")
	}
}

func TestSafeImagePathRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	valid, err := safeImagePath(root, "2026/12/18/photo.png")
	if err != nil || !pathWithin(valid, root) {
		t.Fatalf("valid path rejected: %s %v", valid, err)
	}
	for _, value := range []string{"", ".", "..", "../escape.png", "2026/../../escape.png", "/etc/passwd", `2026\12\18\photo.png`, "2026/12/18/photo.png\x00"} {
		if _, err := safeImagePath(root, value); err == nil {
			t.Fatalf("unsafe path accepted: %q", value)
		}
	}
}
