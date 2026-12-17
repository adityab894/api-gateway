package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"schemasync/internal/config"
	"schemasync/internal/model"
	"schemasync/internal/store/postgres"
	"time"
)

func runGate(ctx context.Context, args []string) (code int) {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	quiet := fs.String("quiet", "", "requested quiet window")
	warn := fs.Bool("warn", false, "print errors and failures but always return zero")
	defer func() {
		if *warn {
			code = exitPass
		}
	}()
	if err := fs.Parse(args); err != nil {
		return exitErr
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: ss gate [--quiet 336h] [--warn] <id>")
		return exitErr
	}
	d, err := fetchDecision(ctx, fs.Arg(0), *quiet)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitErr
	}
	if d.Pass {
		fmt.Printf("PASS: %s (window %s, monitored through %s)\n", d.ChangeID, d.QuietWindow, d.EvaluatedAt.UTC().Format(time.RFC3339))
		return exitPass
	}
	fmt.Printf("FAIL: gate failed for %s\n", d.ChangeID)
	for _, r := range d.Reasons {
		fmt.Println(" -", r)
	}
	return exitFail
}

func fetchDecision(ctx context.Context, id, quiet string) (model.GateDecision, error) {
	var d model.GateDecision
	base := os.Getenv("SCHEMASYNC_URL")
	if base == "" {
		base = "http://127.0.0.1:8787"
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1")) {
		return d, fmt.Errorf("use HTTPS or local http://127.0.0.1 for SCHEMASYNC_URL")
	}
	token := os.Getenv("SCHEMASYNC_TOKEN")
	if len(token) < 32 {
		return d, fmt.Errorf("set SCHEMASYNC_TOKEN")
	}
	q := url.Values{"change": {id}}
	var requested time.Duration
	if quiet != "" {
		requested, err = time.ParseDuration(quiet)
		if err != nil || requested <= 0 {
			return d, fmt.Errorf("invalid quiet duration")
		}
		q.Set("quiet", quiet)
	}
	u = u.JoinPath("v1/gate")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return d, fmt.Errorf("invalid gate URL")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return d, fmt.Errorf("gate request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return d, fmt.Errorf("gate HTTP %d: %q", resp.StatusCode, msg)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &d) != nil || d.ChangeID != id || d.QuietWindow <= 0 || d.QuietWindow < requested || d.EvaluatedAt.IsZero() || d.Pass != (len(d.Reasons) == 0) {
		return d, fmt.Errorf("invalid gate decision")
	}
	return d, nil
}

func runImport(ctx context.Context, cfg config.Config, args []string) int {
	if len(args) != 1 || args[0] != "import" {
		fmt.Fprintln(os.Stderr, "usage: ss evidence import < report.json")
		return exitErr
	}
	var r postgres.Report
	input := &io.LimitedReader{R: os.Stdin, N: 8 << 20}
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || input.N == 0 {
		fmt.Fprintln(os.Stderr, "invalid report (expected one JSON object under 8 MiB)")
		return exitErr
	}
	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitErr
	}
	defer db.Close()
	if err := db.Import(ctx, r); err != nil {
		fmt.Fprintln(os.Stderr, "import failed:", err)
		return exitErr
	}
	fmt.Printf("recorded monitoring interval with %d references\n", len(r.Hits))
	return exitPass
}
