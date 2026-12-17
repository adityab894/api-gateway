// Command sscollect continuously checks one PostgreSQL asset counter.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"schemasync/internal/store/postgres"
)

func main() {
	asset := flag.String("asset", "", "instrumented asset URN")
	once := flag.Bool("once", false, "collect one sample")
	interval := flag.Duration("interval", 15*time.Second, "time between samples")
	flag.Parse()
	if *interval < time.Second || *interval > 30*time.Second || *asset == "" {
		log.Fatal("provide -asset and interval between 1s and 30s")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := postgres.Collect(attempt, os.Getenv("DATABASE_URL"), os.Getenv("SOURCE_DATABASE_URL"), *asset)
		cancel()
		if err != nil {
			log.Print("collection failed; checkpoint has not advanced")
			if *once {
				os.Exit(2)
			}
		}
		if *once {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
