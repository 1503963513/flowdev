package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"flowdev/backend/internal/backup"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	log.SetOutput(stderr)
	command := "daemon"
	if len(args) > 0 {
		command = args[0]
		args = args[1:]
	}
	cfg, err := backup.LoadConfig(os.Getenv)
	if err != nil && command != "help" && command != "--help" && command != "-h" {
		fmt.Fprintln(stderr, "flowdev-backup configuration error:", err)
		return 2
	}
	switch command {
	case "daemon":
		keyValid := true
		if err = backup.ValidateKey(cfg); err != nil {
			keyValid = false
			// Stay alive so a misconfigured deployment is not put into a Docker
			// restart loop that floods administrators. Alert once now and retry
			// through the normal schedule after the operator fixes the mount.
			log.Printf("backup state: FAILED error=%v", err)
			if notifyErr := backup.ReportBackupFailure(ctx, cfg, err); notifyErr != nil {
				log.Printf("backup failure alert could not be persisted: %v", notifyErr)
			}
		}
		if cleanupErr := backup.CleanupStaging(ctx, cfg); cleanupErr != nil {
			log.Printf("backup staging startup cleanup skipped: %v", cleanupErr)
		}
		if keyValid {
			log.Printf("backup worker ready: retention=%d schedule weekday=%d time=%02d:%02d timezone=%s", cfg.Retention, cfg.Weekday, cfg.Hour, cfg.Minute, cfg.Location.String())
		} else {
			log.Printf("backup worker waiting in FAILED state: fix encryption key access, then restart the service or wait for the next scheduled attempt")
		}
		err = backup.RunScheduler(ctx, cfg, func(runCtx context.Context) error {
			_, runErr := backup.RunOnce(runCtx, cfg)
			return runErr
		})
		if err != nil {
			log.Printf("backup worker stopped with error: %v", err)
			fmt.Fprintln(stderr, "flowdev-backup daemon failed:", err)
			return 1
		}
		return 0
	case "backup":
		flagSet := flag.NewFlagSet("backup", flag.ContinueOnError)
		flagSet.SetOutput(stderr)
		if err = flagSet.Parse(args); err != nil {
			return 2
		}
		result, runErr := backup.RunOnce(ctx, cfg)
		if runErr != nil {
			fmt.Fprintln(stderr, backup.FormatRunError(runErr))
			return 1
		}
		writeJSON(stdout, map[string]any{"status": "succeeded", "archive": result.Archive, "created_at": result.CreatedAt, "size_bytes": result.Size, "images": result.ImageCount, "pruned": result.Pruned})
		return 0
	case "list":
		names, listErr := backup.ListArchiveFiles(cfg.BackupDir)
		if listErr != nil {
			fmt.Fprintln(stderr, "list backups failed:", listErr)
			return 1
		}
		type archiveEntry struct {
			Name       string    `json:"name"`
			Size       int64     `json:"size_bytes"`
			ModifiedAt time.Time `json:"modified_at"`
		}
		entries := make([]archiveEntry, 0, len(names))
		for _, name := range names {
			info, statErr := os.Stat(filepath.Join(cfg.BackupDir, name))
			if statErr != nil {
				fmt.Fprintln(stderr, "inspect backup failed:", statErr)
				return 1
			}
			entries = append(entries, archiveEntry{Name: name, Size: info.Size(), ModifiedAt: info.ModTime().UTC()})
		}
		writeJSON(stdout, map[string]any{"backup_dir": cfg.BackupDir, "retention": cfg.Retention, "archives": entries})
		return 0
	case "next-run":
		next, nextErr := backup.NextWeeklyRun(time.Now(), cfg)
		if nextErr != nil {
			fmt.Fprintln(stderr, nextErr)
			return 1
		}
		writeJSON(stdout, map[string]any{"next_run": next.Format(time.RFC3339), "timezone": cfg.Location.String()})
		return 0
	case "verify":
		flags := flag.NewFlagSet("verify", flag.ContinueOnError)
		flags.SetOutput(stderr)
		archivePath := flags.String("archive", "", "encrypted .fdb archive path")
		if err = flags.Parse(args); err != nil {
			return 2
		}
		if *archivePath == "" {
			fmt.Fprintln(stderr, "verify requires --archive")
			return 2
		}
		key, keyErr := backup.LoadKey(cfg)
		if keyErr != nil {
			fmt.Fprintln(stderr, keyErr)
			return 1
		}
		manifest, verifyErr := backup.VerifyArchive(*archivePath, key)
		if verifyErr != nil {
			fmt.Fprintln(stderr, "backup verification failed:", verifyErr)
			return 1
		}
		writeJSON(stdout, map[string]any{"status": "verified", "archive": *archivePath, "created_at": manifest.CreatedAt, "images": len(manifest.Images)})
		return 0
	case "restore":
		flags := flag.NewFlagSet("restore", flag.ContinueOnError)
		flags.SetOutput(stderr)
		archivePath := flags.String("archive", "", "encrypted .fdb archive path")
		targetDatabaseURL := flags.String("target-database-url", "", "new empty PostgreSQL database URL")
		targetImageDir := flags.String("target-image-dir", "", "new or empty image directory")
		if err = flags.Parse(args); err != nil {
			return 2
		}
		if *archivePath == "" || *targetDatabaseURL == "" || *targetImageDir == "" {
			fmt.Fprintln(stderr, "restore requires --archive, --target-database-url and --target-image-dir")
			return 2
		}
		result, restoreErr := backup.RestoreArchive(ctx, cfg, *archivePath, *targetDatabaseURL, *targetImageDir)
		if restoreErr != nil {
			fmt.Fprintln(stderr, "backup restore failed:", restoreErr)
			return 1
		}
		writeJSON(stdout, map[string]any{"status": "restored", "images": result.ImageCount, "target_image_dir": result.TargetImageDir})
		return 0
	case "cleanup-images":
		flags := flag.NewFlagSet("cleanup-images", flag.ContinueOnError)
		flags.SetOutput(stderr)
		cutoffText := flags.String("drafts-before", "", "also remove unbound drafts created before this UTC date (YYYY-MM-DD)")
		if err = flags.Parse(args); err != nil {
			return 2
		}
		var cutoff *time.Time
		if *cutoffText != "" {
			value, parseErr := time.Parse("2006-01-02", *cutoffText)
			if parseErr != nil {
				fmt.Fprintln(stderr, "drafts-before must be YYYY-MM-DD")
				return 2
			}
			cutoff = &value
		}
		result, cleanupErr := backup.CleanupImagesBefore(ctx, cfg, cutoff)
		if errors.Is(cleanupErr, backup.ErrMaintenanceBusy) {
			writeJSON(stdout, map[string]any{"status": "paused_for_backup", "removed_rows": 0})
			return 0
		}
		if cleanupErr != nil {
			fmt.Fprintln(stderr, "image cleanup failed:", cleanupErr)
			return 1
		}
		writeJSON(stdout, map[string]any{"status": "cleaned", "removed_rows": result.RemovedRows, "removed_files": result.RemovedFiles, "missing_files": result.MissingFiles})
		return 0
	case "help", "--help", "-h":
		fmt.Fprintln(stdout, "Usage: flowdev-backup [daemon|backup|list|next-run|verify|restore|cleanup-images] [flags]")
		return 0
	default:
		fmt.Fprintln(stderr, "unknown command:", command)
		return 2
	}
}

func writeJSON(writer io.Writer, value any) {
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}
