// Package httpapi serves SchemaSync gate and telemetry endpoints.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"schemasync/internal/model"
	"schemasync/internal/store"
	"strings"
	"sync/atomic"
	"time"
)

type probe func(context.Context) (int64, error)

// Gate serves the gate, probes and metrics.
func Gate(token [32]byte, min time.Duration, decide decideFunc, check probe) http.Handler {
	var passes, blocks, failures, inflight, elapsed atomic.Int64
	slots := make(chan struct{}, 32)
	mux := http.NewServeMux()
	mux.Handle("/", handler(token, min, func(ctx context.Context, id string, min, window time.Duration) (model.GateDecision, error) {
		select {
		case slots <- struct{}{}:
		default:
			failures.Add(1)
			return model.GateDecision{}, fmt.Errorf("busy")
		}
		start := time.Now()
		inflight.Add(1)
		defer func() { elapsed.Add(time.Since(start).Microseconds()); inflight.Add(-1); <-slots }()
		d, err := decide(ctx, id, min, window)
		switch {
		case err != nil:
			failures.Add(1)
		case d.Pass:
			passes.Add(1)
		default:
			blocks.Add(1)
		}
		return d, err
	}))
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if _, err := check(ctx); err != nil {
			http.Error(w, "registry unavailable", 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		hash := sha256.Sum256([]byte(raw))
		if !ok || subtle.ConstantTimeCompare(hash[:], token[:]) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		stale, err := check(ctx)
		up := 1
		if err != nil {
			up = 0
			stale = -1
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `schemasync_database_up %d
schemasync_stale_assets %d
schemasync_gate_total{result="pass"} %d
schemasync_gate_total{result="block"} %d
schemasync_gate_total{result="error"} %d
schemasync_gate_inflight %d
schemasync_gate_duration_seconds_total %f
`, up, stale, passes.Load(), blocks.Load(), failures.Load(), inflight.Load(), float64(elapsed.Load())/1e6)
	})
	return mux
}

type decideFunc func(context.Context, string, time.Duration, time.Duration) (model.GateDecision, error)

func handler(token [32]byte, min time.Duration, decide decideFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("GET /v1/gate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		digest := sha256.Sum256([]byte(raw))
		if !ok || subtle.ConstantTimeCompare(digest[:], token[:]) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		q := r.URL.Query()
		id := q.Get("change")
		window := min
		if q.Has("quiet") {
			var err error
			window, err = time.ParseDuration(q.Get("quiet"))
			if err != nil || window < min || len(q["quiet"]) != 1 {
				http.Error(w, "invalid quiet window, minimum "+min.String(), 400)
				return
			}
		}
		if len(q["change"]) != 1 || strings.TrimSpace(id) == "" || len(id) > 256 {
			http.Error(w, "invalid change", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		d, err := decide(ctx, id, min, window)
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "unknown change", 404)
			return
		}
		if err != nil {
			log.Print("gate evaluation failed")
			http.Error(w, "gate unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(d); err != nil {
			log.Print("response write failed")
		}
	})
	return mux
}
