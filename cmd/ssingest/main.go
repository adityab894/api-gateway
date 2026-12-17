// Command ssingest accepts bodyless, authenticated access and heartbeat signals.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"schemasync/internal/httpapi"

	"syscall"
	"time"

	"schemasync/internal/store/postgres"
)

var ingest = httpapi.Ingest

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := os.Getenv("SCHEMASYNC_INGEST_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8788"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		log.Fatal("bind to 127.0.0.1:PORT")
	}
	start, cancel := context.WithTimeout(ctx, 10*time.Second)
	db, err := postgres.OpenIngest(start, os.Getenv("DATABASE_URL"))
	cancel()
	if err != nil {
		log.Fatal("registry unavailable")
	}
	defer db.Close()
	srv := http.Server{Addr: addr, Handler: ingest(db.Record), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		closing, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_ = srv.Shutdown(closing)
		close(done)
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
