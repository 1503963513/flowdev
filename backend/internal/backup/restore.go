package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

type RestoreResult struct {
	Archive        string
	ImageCount     int
	TargetImageDir string
}

// RestoreArchive restores an authenticated archive into an explicitly supplied,
// empty target database and a new or empty image directory. It never connects
// to the configured source database with write intent and refuses the source as
// a target. Restore is always operator-invoked; no daemon calls this function.
func RestoreArchive(ctx context.Context, cfg Config, archivePath, targetDatabaseURL, targetImageDir string) (result RestoreResult, retErr error) {
	key, err := loadKey(cfg.KeyFile)
	if err != nil {
		return RestoreResult{}, err
	}
	targetDatabaseURL = strings.TrimSpace(targetDatabaseURL)
	targetImageDir = strings.TrimSpace(targetImageDir)
	if targetDatabaseURL == "" || targetImageDir == "" {
		return RestoreResult{}, errors.New("explicit target database URL and target image directory are required")
	}
	sourceConfig, err := pgx.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return RestoreResult{}, errors.New("configured source database URL is invalid")
	}
	targetConfig, err := pgx.ParseConfig(targetDatabaseURL)
	if err != nil {
		return RestoreResult{}, errors.New("target database URL is invalid")
	}
	if strings.EqualFold(sourceConfig.Host, targetConfig.Host) && sourceConfig.Port == targetConfig.Port && sourceConfig.Database == targetConfig.Database {
		return RestoreResult{}, errors.New("refusing to restore over the configured source database; choose a new independent target database")
	}
	absoluteImageDir, err := filepath.Abs(filepath.Clean(targetImageDir))
	if err != nil || filepath.Dir(absoluteImageDir) == absoluteImageDir {
		return RestoreResult{}, errors.New("target image directory is invalid")
	}
	if info, statErr := os.Lstat(absoluteImageDir); statErr == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return RestoreResult{}, errors.New("target image directory must be an ordinary directory")
		}
		entries, readErr := os.ReadDir(absoluteImageDir)
		if readErr != nil {
			return RestoreResult{}, fmt.Errorf("inspect target image directory: %w", readErr)
		}
		if len(entries) != 0 {
			return RestoreResult{}, errors.New("target image directory is not empty; refusing to overwrite existing images")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return RestoreResult{}, fmt.Errorf("inspect target image directory: %w", statErr)
	}

	targetDB, err := sql.Open("pgx", targetDatabaseURL)
	if err != nil {
		return RestoreResult{}, errors.New("cannot open target database")
	}
	if err = targetDB.PingContext(ctx); err != nil {
		_ = targetDB.Close()
		return RestoreResult{}, fmt.Errorf("connect to empty target database: %w", err)
	}
	var targetSystemID string
	var targetDatabaseOID int64
	if err = targetDB.QueryRowContext(ctx, `SELECT (pg_control_system()).system_identifier::text, oid::bigint FROM pg_database WHERE datname=current_database()`).Scan(&targetSystemID, &targetDatabaseOID); err != nil {
		_ = targetDB.Close()
		return RestoreResult{}, fmt.Errorf("identify target database: %w", err)
	}
	var objectCount int
	if err = targetDB.QueryRowContext(ctx, `SELECT count(*) FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
		WHERE c.relkind IN ('r','p','v','m','S','f')
		AND n.nspname NOT IN ('pg_catalog','information_schema')
		AND n.nspname NOT LIKE 'pg_toast%' AND n.nspname NOT LIKE 'pg_temp%'`).Scan(&objectCount); err != nil {
		_ = targetDB.Close()
		return RestoreResult{}, fmt.Errorf("inspect target database: %w", err)
	}
	_ = targetDB.Close()
	if objectCount != 0 {
		return RestoreResult{}, errors.New("target database is not empty; refusing to overwrite existing data")
	}

	parent := filepath.Dir(absoluteImageDir)
	if err = os.MkdirAll(parent, 0o700); err != nil {
		return RestoreResult{}, fmt.Errorf("create target parent directory: %w", err)
	}
	stagingDir, err := os.MkdirTemp(parent, ".flowdev-restore-*")
	if err != nil {
		return RestoreResult{}, fmt.Errorf("create private restore staging directory: %w", err)
	}
	defer func() {
		if cleanupErr := os.RemoveAll(stagingDir); cleanupErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("remove plaintext restore staging directory %s: %w; the database or images may already be restored; verify the target before retrying", stagingDir, cleanupErr))
		}
	}()
	if err = os.Chmod(stagingDir, 0o700); err != nil {
		return RestoreResult{}, fmt.Errorf("protect restore staging directory: %w", err)
	}
	manifest, err := inspectArchive(archivePath, key, stagingDir)
	if err != nil {
		return RestoreResult{}, err
	}
	if err = checkRestoreIdentity(manifest, targetSystemID, targetDatabaseOID); err != nil {
		return RestoreResult{}, err
	}
	dumpPath := filepath.Join(stagingDir, databaseArchivePath)
	if err = runPgRestore(ctx, cfg, dumpPath, targetDatabaseURL); err != nil {
		return RestoreResult{}, err
	}
	imagesDir := filepath.Join(stagingDir, "images")
	if err = os.MkdirAll(imagesDir, 0o700); err != nil {
		return RestoreResult{}, fmt.Errorf("prepare restored image directory: %w", err)
	}
	if info, statErr := os.Lstat(absoluteImageDir); statErr == nil && info.IsDir() {
		if err = os.Remove(absoluteImageDir); err != nil {
			return RestoreResult{}, fmt.Errorf("database restored, but empty image target could not be replaced: %w", err)
		}
	}
	if err = os.Rename(imagesDir, absoluteImageDir); err != nil {
		return RestoreResult{}, fmt.Errorf("database restored, but installing restored images failed: %w", err)
	}
	return RestoreResult{Archive: archivePath, ImageCount: len(manifest.Images), TargetImageDir: absoluteImageDir}, nil
}

func checkRestoreIdentity(manifest Manifest, targetSystemID string, targetDatabaseOID int64) error {
	if manifest.SourceSystemID == "" || manifest.SourceDatabaseOID <= 0 || targetSystemID == "" || targetDatabaseOID <= 0 {
		return errors.New("database identity is unavailable; refusing unsafe restore")
	}
	if manifest.SourceSystemID == targetSystemID && manifest.SourceDatabaseOID == targetDatabaseOID {
		return errors.New("target is the archive's source database; refusing restore")
	}
	return nil
}

func runPgRestore(ctx context.Context, cfg Config, dumpPath, targetDatabaseURL string) error {
	args := []string{
		"--exit-on-error",
		"--single-transaction",
		"--no-owner",
		"--no-privileges",
		"--dbname=" + targetDatabaseURL,
		dumpPath,
	}
	command := exec.CommandContext(ctx, cfg.PgRestore, args...)
	command.Env = append(os.Environ(), "PGCONNECT_TIMEOUT=15")
	output := &limitedBuffer{limit: 8192}
	command.Stdout = output
	command.Stderr = output
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(output.buffer.String())
		detail = strings.ReplaceAll(detail, targetDatabaseURL, "[target-database-url]")
		if cfg.DatabaseURL != "" {
			detail = strings.ReplaceAll(detail, cfg.DatabaseURL, "[source-database-url]")
		}
		if detail != "" {
			return fmt.Errorf("pg_restore failed: %w: %s", err, detail)
		}
		return fmt.Errorf("pg_restore failed: %w", err)
	}
	return nil
}
