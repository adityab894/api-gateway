//go:build integration

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"schemasync/internal/model"
	"schemasync/internal/store/postgres"
)

func TestConcurrentGate(t *testing.T) {
	ctx := context.Background()
	db, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Add(-time.Second)
	id := fmt.Sprintf("load-%d", now.UnixNano())
	asset := "pg://test/" + id
	must(db.CreateChange(ctx, model.Change{ID: id, AssetURN: asset}))
	must(db.UpsertChangeConsumer(ctx, model.ChangeConsumer{ChangeID: id, ConsumerName: "billing", Status: model.StatusNotified, Owner: "team"}))
	must(db.SetConsumerStatus(ctx, id, "billing", model.StatusMigrated, "", ""))
	report := postgres.Report{Asset: asset, Start: now.Add(-2 * time.Hour), End: now, Hits: []postgres.Hit{}}
	must(db.Import(ctx, report))
	server := httptest.NewServer(service(sha256.Sum256([]byte("test")), time.Hour, db.Decide, db.Probe))
	defer server.Close()
	client := server.Client()
	client.Timeout = 15 * time.Second
	const workers = 8
	const rounds = 20
	for _, pass := range []bool{true, false} {
		if !pass {
			report.Hits = make([]postgres.Hit, 1000)
			for i := range report.Hits {
				report.Hits[i] = postgres.Hit{Consumer: "billing", SeenAt: now}
			}
			must(db.Import(ctx, report))
		}
		start := time.Now()
		times := make([]time.Duration, workers*rounds)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() {
				for j := range rounds {
					req, _ := http.NewRequest("GET", server.URL+"/v1/gate?change="+id, nil)
					req.Header.Set("Authorization", "Bearer test")
					begin := time.Now()
					resp, err := client.Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					var d model.GateDecision
					err = json.NewDecoder(resp.Body).Decode(&d)
					resp.Body.Close()
					if err != nil || resp.StatusCode != 200 || d.ChangeID != id || d.Pass != pass || (!pass && len(d.Reasons) == 0) {
						t.Errorf("invalid decision %v %d %+v", err, resp.StatusCode, d)
						return
					}
					times[i*rounds+j] = time.Since(begin)
				}
			})
		}
		wg.Wait()
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("pass=%v n=%d workers=%d p95=%s throughput=%.1f/s", pass, len(times), workers, times[len(times)*95/100], float64(len(times))/time.Since(start).Seconds())
	}
}
