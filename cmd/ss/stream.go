package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"schemasync/internal/config"
	"schemasync/internal/store/postgres"
)

func runStream(ctx context.Context, cfg config.Config, args []string) int {
	fs := flag.NewFlagSet("stream", flag.ContinueOnError)
	asset := fs.String("asset", "", "api:// or event:// URN")
	source := fs.String("source", "", "unique instrumented source")
	consumer := fs.String("consumer", "", "fixed trusted identity, omit for shared traffic")
	disable := fs.Bool("disable", false, "invalidate token and block coverage")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return exitErr
	}
	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open registry")
		return exitErr
	}
	defer db.Close()
	if err = db.ConfigureStream(ctx, *asset, *source, *consumer, os.Getenv("SCHEMASYNC_STREAM_TOKEN"), *disable); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitErr
	}
	fmt.Println("stream configuration saved")
	return exitPass
}
