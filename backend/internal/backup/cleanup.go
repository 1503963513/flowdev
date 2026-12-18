package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"flowdev/backend/internal/maintenance"
)

var ErrMaintenanceBusy = errors.New("a backup or image cleanup is already in progress")

type CleanupResult struct {
	RemovedRows  int
	RemovedFiles int
	MissingFiles int
	FailedRows   int
}

// CleanupImages removes only image records explicitly tombstoned after draft
// deletion, comment attachment removal, or task detachment. A draft that was
// never detached is never eligible. Physical files are removed before their
// tombstones so an interrupted cleanup can be retried safely.
//
// The cleanup takes a non-blocking session advisory lock. If a backup owns the
// lock it returns ErrMaintenanceBusy without deleting anything.
func CleanupImages(ctx context.Context, cfg Config) (CleanupResult, error) {
	return CleanupImagesBefore(ctx, cfg, nil)
}

// CleanupImagesBefore also permits an operator to remove unbound drafts older
// than an explicit cutoff. A draft may still be open on another device; this
// option must only be used after the administrator has assessed that risk.
func CleanupImagesBefore(ctx context.Context, cfg Config, draftsBefore *time.Time) (CleanupResult, error) {
	var result CleanupResult
	if draftsBefore != nil && draftsBefore.After(time.Now().UTC().Add(-24*time.Hour)) {
		return result, errors.New("draft cutoff must be at least 24 hours in the past")
	}
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return result, fmt.Errorf("open database for image cleanup: %w", err)
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		return result, fmt.Errorf("connect database for image cleanup: %w", err)
	}
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return result, fmt.Errorf("reserve cleanup lock connection: %w", err)
	}
	defer lockConn.Close()
	var locked bool
	if err = lockConn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, maintenance.LockKey).Scan(&locked); err != nil {
		return result, fmt.Errorf("try image cleanup lock: %w", err)
	}
	if !locked {
		return result, ErrMaintenanceBusy
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = lockConn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, maintenance.LockKey)
		cancel()
	}()

	// Commit draft tombstones before removing files. If the process crashes or
	// the cleanup transaction rolls back, no live draft points at a lost file.
	if draftsBefore != nil {
		_, err = db.ExecContext(ctx, `UPDATE images SET deleted_at = now()
			WHERE deleted_at IS NULL AND detached_at IS NULL AND task_id IS NULL
			AND comment_id IS NULL AND created_at < $1::timestamptz`, draftsBefore)
		if err != nil {
			return result, fmt.Errorf("mark expired drafts for cleanup: %w", err)
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin image cleanup: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id::text,storage_path FROM images
		WHERE deleted_at IS NOT NULL OR detached_at IS NOT NULL
		ORDER BY id FOR UPDATE`)
	if err != nil {
		return result, fmt.Errorf("list eligible images for cleanup: %w", err)
	}
	type candidate struct {
		id     string
		stored string
	}
	candidates := make([]candidate, 0)
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.id, &item.stored); err != nil {
			_ = rows.Close()
			return result, fmt.Errorf("read eligible image metadata: %w", err)
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return result, fmt.Errorf("iterate eligible images: %w", err)
	}
	if err = rows.Close(); err != nil {
		return result, fmt.Errorf("close eligible image rows: %w", err)
	}
	var cleanupErrors []error
	for _, item := range candidates {
		if err = ctx.Err(); err != nil {
			cleanupErrors = append(cleanupErrors, err)
			break
		}
		absolute, pathErr := safeImagePath(cfg.ImageDir, item.stored)
		if pathErr != nil {
			result.FailedRows++
			cleanupErrors = append(cleanupErrors, fmt.Errorf("image id %s has unsafe storage path", item.id))
			continue
		}
		removeErr := os.Remove(absolute)
		switch {
		case removeErr == nil:
			result.RemovedFiles++
		case errors.Is(removeErr, os.ErrNotExist):
			result.MissingFiles++
		default:
			result.FailedRows++
			cleanupErrors = append(cleanupErrors, fmt.Errorf("remove image id %s: %w", item.id, removeErr))
			continue
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM images WHERE id=$1::bigint
			AND (deleted_at IS NOT NULL OR detached_at IS NOT NULL)`, item.id); err != nil {
			result.FailedRows++
			cleanupErrors = append(cleanupErrors, fmt.Errorf("delete image tombstone %s: %w", item.id, err))
			// A removed file with a remaining tombstone is safe to retry.
			continue
		}
		result.RemovedRows++
	}
	if err = tx.Commit(); err != nil {
		return CleanupResult{}, fmt.Errorf("commit image cleanup: %w", err)
	}
	return result, errors.Join(cleanupErrors...)
}
