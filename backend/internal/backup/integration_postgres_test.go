package backup_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"flowdev/backend/internal/auth"
	"flowdev/backend/internal/backup"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func integrationDatabaseURL(t *testing.T, adminURL, database string) string {
	t.Helper()
	parsed, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + database
	return parsed.String()
}

func integrationPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
	picture.Set(0, 0, color.RGBA{R: 220, G: 50, B: 40, A: 255})
	var result bytes.Buffer
	if err := png.Encode(&result, picture); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}

// TestPostgresBackupRestoreIntegration is opt-in because it creates and drops
// two real PostgreSQL databases. Run it inside the backup image or another Linux
// environment containing pg_dump and pg_restore:
//
// FLOWDEV_BACKUP_INTEGRATION_ADMIN_URL=postgres://flowdev:password@host:port/flowdev?sslmode=disable go test ./internal/backup -run TestPostgresBackupRestoreIntegration -v
func TestPostgresBackupRestoreIntegration(t *testing.T) {
	adminURL := os.Getenv("FLOWDEV_BACKUP_INTEGRATION_ADMIN_URL")
	if adminURL == "" {
		t.Skip("FLOWDEV_BACKUP_INTEGRATION_ADMIN_URL not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	adminDB, err := sql.Open("pgx", adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adminDB.Close() })
	randomBytes := make([]byte, 5)
	if _, err = rand.Read(randomBytes); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(randomBytes)
	sourceName := "flowdev_backup_it_source_" + suffix
	targetName := "flowdev_backup_it_target_" + suffix
	for _, name := range []string{sourceName, targetName} {
		if _, err = adminDB.ExecContext(ctx, `CREATE DATABASE `+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Fatalf("create integration database: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = adminDB.ExecContext(context.Background(), `DROP DATABASE IF EXISTS `+pgx.Identifier{sourceName}.Sanitize()+` WITH (FORCE)`)
		_, _ = adminDB.ExecContext(context.Background(), `DROP DATABASE IF EXISTS `+pgx.Identifier{targetName}.Sanitize()+` WITH (FORCE)`)
	})
	sourceURL := integrationDatabaseURL(t, adminURL, sourceName)
	targetURL := integrationDatabaseURL(t, adminURL, targetName)

	root := t.TempDir()
	imageDir := filepath.Join(root, "images")
	backupDir := filepath.Join(root, "offsite")
	stagingDir := filepath.Join(root, "staging")
	keyFile := filepath.Join(root, "secrets", "backup.key")
	if err = os.MkdirAll(imageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyFile, key, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMAGE_STORAGE_DIR", imageDir)
	t.Setenv("BACKUP_TIMEZONE", "Asia/Shanghai")
	store, err := auth.Open(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err = store.Initialize(ctx, "admin", "IntegrationAdmin!123"); err != nil {
		t.Fatal(err)
	}
	session, err := store.Login(ctx, "admin", "IntegrationAdmin!123", false)
	if err != nil {
		t.Fatal(err)
	}
	actorID := session.User.ID
	project, err := store.CreateProject(ctx, actorID, auth.CreateProjectInput{Name: "Backup integration project", AdminIDs: []string{actorID}})
	if err != nil {
		t.Fatal(err)
	}
	pngData := integrationPNG(t)
	attached, err := store.UploadImage(ctx, actorID, project.ID, bytes.NewReader(pngData), "attached.png")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := store.UploadImage(ctx, actorID, project.ID, bytes.NewReader(pngData), "draft.png")
	if err != nil {
		t.Fatal(err)
	}
	tombstoned, err := store.UploadImage(ctx, actorID, project.ID, bytes.NewReader(pngData), "deleted.png")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteImage(ctx, actorID, tombstoned.ID); err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateTask(ctx, actorID, project.ID, auth.CreateTaskInput{Title: "Verify encrypted backup", ImageIDs: []string{attached.ID}})
	if err != nil {
		t.Fatal(err)
	}

	cfg := backup.Config{
		DatabaseURL: sourceURL, ImageDir: imageDir, BackupDir: backupDir, StagingDir: stagingDir, KeyFile: keyFile,
		Location: time.FixedZone("Asia/Shanghai", 8*3600), Weekday: time.Sunday, Hour: 2, Retention: 4, PgDump: "pg_dump", PgRestore: "pg_restore",
	}
	// Keep the real pg_dump under test but delay it through an executable wrapper
	// so the cleanup attempt below definitely overlaps the backup's snapshot.
	syncDir := filepath.Join(root, "sync")
	if err = os.MkdirAll(syncDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLOWDEV_TEST_SYNC", syncDir)
	wrapper := filepath.Join(root, "slow-pg-dump")
	script := "#!/bin/sh\ntouch \"$FLOWDEV_TEST_SYNC/dump-started\"\nwhile [ ! -f \"$FLOWDEV_TEST_SYNC/release\" ]; do sleep 0.05; done\nexec pg_dump \"$@\"\n"
	if runtime.GOOS == "windows" {
		wrapper += ".cmd"
		script = "@echo off\r\nif not exist \"%FLOWDEV_TEST_SYNC%\\dump-started\" type nul > \"%FLOWDEV_TEST_SYNC%\\dump-started\"\r\n:wait\r\nif exist \"%FLOWDEV_TEST_SYNC%\\release\" goto run\r\ntimeout /t 1 /nobreak >nul\r\ngoto wait\r\n:run\r\npg_dump %*\r\n"
	}
	if err = os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg.PgDump = wrapper
	type outcome struct {
		result backup.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, runErr := backup.RunOnce(ctx, cfg)
		done <- outcome{result: result, err: runErr}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, statErr := os.Stat(filepath.Join(syncDir, "dump-started")); statErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("backup did not reach pg_dump stage")
		}
		time.Sleep(20 * time.Millisecond)
	}
	release := filepath.Join(syncDir, "release")
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("release"), 0o600) })
	cleanupResult, cleanupErr := backup.CleanupImages(ctx, cfg)
	if !errors.Is(cleanupErr, backup.ErrMaintenanceBusy) || cleanupResult.RemovedRows != 0 {
		t.Fatalf("cleanup was not paused during backup: result=%+v err=%v", cleanupResult, cleanupErr)
	}
	sourceDB, err := sql.Open("pgx", sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	defer sourceDB.Close()
	var tombstoneRows int
	if err = sourceDB.QueryRowContext(ctx, `SELECT count(*) FROM images WHERE id=$1::bigint AND deleted_at IS NOT NULL`, tombstoned.ID).Scan(&tombstoneRows); err != nil || tombstoneRows != 1 {
		t.Fatalf("paused cleanup changed tombstone: rows=%d err=%v", tombstoneRows, err)
	}
	if err = os.WriteFile(release, []byte("release"), 0o600); err != nil {
		t.Fatal(err)
	}
	var completed outcome
	select {
	case completed = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("backup did not finish after release")
	}
	if completed.err != nil {
		t.Fatalf("backup failed: %v", completed.err)
	}
	if completed.result.ImageCount != 2 {
		t.Fatalf("expected two active images, got %d", completed.result.ImageCount)
	}
	archiveBytes, err := os.ReadFile(completed.result.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(archiveBytes, []byte{'F', 'L', 'O', 'W', 'B', 'A', 'K', 1}) || bytes.Contains(archiveBytes, []byte("IntegrationAdmin!123")) {
		t.Fatal("backup is not using the authenticated encrypted format or leaked plaintext")
	}
	manifest, err := backup.VerifyArchive(completed.result.Archive, key)
	if err != nil || len(manifest.Images) != 2 {
		t.Fatalf("verify failed: images=%d err=%v", len(manifest.Images), err)
	}
	if _, err = backup.RestoreArchive(ctx, cfg, completed.result.Archive, sourceURL, filepath.Join(root, "refused-images")); err == nil {
		t.Fatal("restore over source database was accepted")
	}

	cleanupResult, cleanupErr = backup.CleanupImages(ctx, cfg)
	if cleanupErr != nil || cleanupResult.RemovedFiles != 1 || cleanupResult.RemovedRows != 1 {
		t.Fatalf("cleanup after backup failed: result=%+v err=%v", cleanupResult, cleanupErr)
	}
	restoredDir := filepath.Join(root, "restored-images")
	restored, err := backup.RestoreArchive(ctx, cfg, completed.result.Archive, targetURL, restoredDir)
	if err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if restored.ImageCount != 2 {
		t.Fatalf("restored images=%d", restored.ImageCount)
	}
	targetDB, err := sql.Open("pgx", targetURL)
	if err != nil {
		t.Fatal(err)
	}
	defer targetDB.Close()
	var users, projects, tasks, activeImages int
	if err = targetDB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM users),(SELECT count(*) FROM projects),(SELECT count(*) FROM tasks),(SELECT count(*) FROM images WHERE deleted_at IS NULL)`).Scan(&users, &projects, &tasks, &activeImages); err != nil {
		t.Fatal(err)
	}
	if users != 1 || projects != 1 || tasks != 1 || activeImages != 2 {
		t.Fatalf("restored database mismatch: users=%d projects=%d tasks=%d active_images=%d", users, projects, tasks, activeImages)
	}
	sourceFiles, err := filepath.Glob(filepath.Join(imageDir, "*", "*", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	restoredFiles, err := filepath.Glob(filepath.Join(restoredDir, "*", "*", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sourceFiles) != 2 || len(restoredFiles) != 2 {
		t.Fatalf("image file counts source=%d restored=%d", len(sourceFiles), len(restoredFiles))
	}
	for _, sourceFile := range sourceFiles {
		relative, relErr := filepath.Rel(imageDir, sourceFile)
		if relErr != nil {
			t.Fatal(relErr)
		}
		want, readErr := os.ReadFile(sourceFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		got, readErr := os.ReadFile(filepath.Join(restoredDir, relative))
		if readErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored image %s differs: %v", relative, readErr)
		}
	}
	if _, err = backup.RestoreArchive(ctx, cfg, completed.result.Archive, targetURL, filepath.Join(root, "second-target-images")); err == nil {
		t.Fatal("restore over non-empty target database was accepted")
	}

	// A reachable database and missing source image must fail visibly, leave the
	// published archive intact, and persist a system alert for active administrators.
	beforeFailure, _ := os.ReadDir(backupDir)
	cfg.ImageDir = filepath.Join(root, "missing-images")
	if _, err = backup.RunOnce(ctx, cfg); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("missing image backup did not fail clearly: %v", err)
	}
	afterFailure, _ := os.ReadDir(backupDir)
	if len(afterFailure) != len(beforeFailure) {
		t.Fatal("failed backup published or removed archives")
	}
	var alerts int
	if err = sourceDB.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id=$1::bigint AND kind='system.backup_failed'`, actorID).Scan(&alerts); err != nil || alerts == 0 {
		t.Fatalf("administrator backup alert missing: count=%d err=%v", alerts, err)
	}
	var alertBody string
	if err = sourceDB.QueryRowContext(ctx, `SELECT body FROM notifications WHERE user_id=$1::bigint AND kind='system.backup_failed' ORDER BY id DESC LIMIT 1`, actorID).Scan(&alertBody); err != nil || !strings.Contains(alertBody, "备份失败") || !utf8.ValidString(alertBody) || strings.Contains(alertBody, cfg.ImageDir) {
		t.Fatalf("administrator alert is invalid or contains a local path: body=%q err=%v", alertBody, err)
	}
	cfg.ImageDir = imageDir
	if _, err = sourceDB.ExecContext(ctx, `UPDATE images SET created_at=now()-interval '8 days' WHERE id=$1::bigint`, draft.ID); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().UTC().Add(-7 * 24 * time.Hour)
	cleanupResult, cleanupErr = backup.CleanupImagesBefore(ctx, cfg, &cutoff)
	if cleanupErr != nil || cleanupResult.RemovedRows != 1 || cleanupResult.RemovedFiles != 1 {
		t.Fatalf("explicit old draft cleanup: result=%+v err=%v", cleanupResult, cleanupErr)
	}
	var attachedCount int
	if err = sourceDB.QueryRowContext(ctx, `SELECT count(*) FROM images WHERE id=$1::bigint`, attached.ID).Scan(&attachedCount); err != nil || attachedCount != 1 {
		t.Fatalf("attached image was removed: count=%d err=%v", attachedCount, err)
	}
	if draft.ID == "" || tombstoned.ID == "" {
		t.Fatal("test upload did not produce identifiers")
	}
}
