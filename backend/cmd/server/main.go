package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"flowdev/backend/internal/auth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	releases, err := auth.LoadClientReleases(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	store, err := auth.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	if err := store.Initialize(ctx, os.Getenv("INITIAL_ADMIN_USERNAME"), os.Getenv("INITIAL_ADMIN_PASSWORD")); err != nil {
		log.Fatal(err)
	}
	diskConfig, err := auth.LoadDiskMonitorConfig()
	if err != nil {
		log.Fatalf("disk monitor configuration: %v", err)
	}
	go store.RunNotificationWorker(ctx, 5*time.Second)
	go store.RunDiskMonitor(ctx, diskConfig)
	address := os.Getenv("LISTEN_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: address, Handler: auth.NewHandlerWithReleases(store, releases), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Printf("listening on %s", address)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
