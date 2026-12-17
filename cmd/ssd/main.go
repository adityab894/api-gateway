// Command ssd serves read-only SchemaSync gate decisions.
package main

import (
	"context"
	"crypto/sha256"
	"schemasync/internal/httpapi"

	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"schemasync/internal/config"

	"schemasync/internal/store/postgres"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load("")
	if err != nil {
		log.Fatal("invalid server configuration")
	}
	secret := os.Getenv("SCHEMASYNC_TOKEN")
	if len(secret) < 32 {
		log.Fatal("set SCHEMASYNC_TOKEN to at least 32 random characters")
	}
	digest := sha256.Sum256([]byte(secret))
	os.Unsetenv("SCHEMASYNC_TOKEN")
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	db, err := postgres.OpenReader(startup, cfg.DatabaseURL)
	cancel()
	if err != nil {
		log.Fatal("database startup failed: check DATABASE_URL and schema setup (run ss change list as admin first)")
	}
	defer db.Close()
	addr := os.Getenv("SCHEMASYNC_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8787"
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		log.Fatal("bind to IPv4 loopback only")
	}
	server := &http.Server{Addr: addr, Handler: httpapi.Gate(digest, cfg.MinQuietWindow, db.Decide, db.Probe), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			log.Print("shutdown timed out")
		}
		close(done)
	}()
	log.Printf("SchemaSync listening on %s, minimum %s", server.Addr, cfg.MinQuietWindow)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
