// Command api runs the dashboard, gate and optional ingestion endpoints on one port.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"schemasync/internal/config"
	"schemasync/internal/httpapi"
	"schemasync/internal/store/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load("")
	if err != nil {
		log.Fatal("invalid registry configuration")
	}
	gateToken := os.Getenv("SCHEMASYNC_TOKEN")
	if len(gateToken) < 32 {
		log.Fatal("set SCHEMASYNC_TOKEN to a random secret of at least 32 characters")
	}
	digest := sha256.Sum256([]byte(gateToken))
	users, err := parseUsers(os.Getenv("DASHBOARD_USERS"), digest)
	if err != nil {
		log.Fatal("invalid DASHBOARD_USERS configuration")
	}
	startup, cancel := context.WithTimeout(ctx, 12*time.Second)
	db, err := postgres.OpenReader(startup, cfg.DatabaseURL)
	if err != nil {
		log.Fatal("cannot open migrated registry with DATABASE_URL")
	}
	defer db.Close()
	mux := http.NewServeMux()
	mux.Handle("/", httpapi.Gate(digest, cfg.MinQuietWindow, db.Decide, db.Probe))
	if dsn := os.Getenv("INGEST_DATABASE_URL"); dsn != "" {
		writer, err := postgres.OpenIngest(startup, dsn)
		if err != nil {
			log.Fatal("cannot connect ingestion service")
		}
		defer writer.Close()
		mux.Handle("POST /v1/{kind}/{action}", httpapi.Ingest(writer.Record))
	}
	cancel()
	dashboard(mux, users, db.Dashboard, postgres.Transition, cfg.MinQuietWindow)
	addr := "127.0.0.1:3000"
	if port := os.Getenv("PORT"); port != "" {
		addr = "127.0.0.1:" + port
		if os.Getenv("VERCEL") != "" || os.Getenv("SS_LISTEN_ALL") == "1" {
			addr = ":" + port
		}
	}
	srv := http.Server{Addr: addr, Handler: headers(mux), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 6 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		closing, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		defer close(done)
		_ = srv.Shutdown(closing)
	}()
	log.Printf("SchemaSync dashboard listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
