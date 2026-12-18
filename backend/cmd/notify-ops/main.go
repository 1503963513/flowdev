// Command notify-ops records an operational alert without exposing an HTTP endpoint.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"flowdev/backend/internal/auth"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "backup-failed" {
		log.Fatal("usage: flowdev-notify backup-failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := auth.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("backup alert: %v", err)
	}
	defer store.Close()
	if _, err = store.NotifySystemAdmins(ctx, "system.backup_failed", "备份失败", "最近一次备份失败，请检查备份日志。"); err != nil {
		log.Fatalf("backup alert: %v", err)
	}
	log.Print("backup failure notification recorded")
}
