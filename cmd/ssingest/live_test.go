//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"schemasync/internal/model"
	"schemasync/internal/store/postgres"
	"schemasync/telemetry"
)

func TestMixedTraffic(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := httptest.NewServer(ingest(func(ctx context.Context, token [32]byte, kind string, hit bool) (bool, error) {
		ok, err := db.Record(ctx, token, kind, hit)
		if err != nil {
			t.Errorf("record failed: %v", err)
		}
		return ok, err
	}))
	defer server.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"api", "event"} {
		id := fmt.Sprintf("%s-%d", kind, time.Now().UnixNano())
		asset := kind + "://orders/" + id
		must(db.CreateChange(ctx, model.Change{ID: id, AssetURN: asset}))
		must(db.UpsertChangeConsumer(ctx, model.ChangeConsumer{ChangeID: id, ConsumerName: "billing", Owner: "orders", Status: model.StatusNotified}))
		must(db.SetConsumerStatus(ctx, id, "billing", model.StatusMigrated, "", ""))
		now := time.Now().UTC().Add(-time.Second)
		must(db.Import(ctx, postgres.Report{Asset: asset, Start: now.Add(-time.Hour), End: now, Hits: []postgres.Hit{}}))
		decide := func(pass bool) {
			t.Helper()
			d, err := db.Decide(ctx, id, 20*time.Millisecond, 0)
			must(err)
			if d.Pass != pass {
				t.Fatalf("decision %+v", d)
			}
		}
		decide(false)
		var clients []*telemetry.Client
		for _, source := range []string{"primary", "secondary"} {
			token := rand.Text() + rand.Text()
			must(db.ConfigureStream(ctx, asset, source, "billing", token, false))
			client, err := telemetry.New(server.URL, kind, token)
			must(err)
			clients = append(clients, client)
		}
		must(clients[0].Heartbeat(ctx))
		time.Sleep(30 * time.Millisecond)
		must(clients[0].Heartbeat(ctx))
		decide(false)
		must(clients[1].Heartbeat(ctx))
		time.Sleep(30 * time.Millisecond)
		for _, client := range clients {
			must(client.Heartbeat(ctx))
		}
		decide(true)
		must(clients[0].Access(ctx))
		decide(false)
		const workers = 8
		const rounds = 25
		times := make([]time.Duration, workers*rounds)
		begin := time.Now()
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() {
				for j := range rounds {
					start := time.Now()
					var e error
					c := clients[i%2]
					switch j % 5 {
					case 0:
						e = c.Heartbeat(ctx)
					case 1:
						var d model.GateDecision
						d, e = db.Decide(ctx, id, time.Hour, 0)
						if d.Pass {
							t.Error("unsafe pass")
						}
					default:
						if kind == "event" {
							e = c.Event(ctx, func(context.Context) error { return nil })
						} else {
							e = c.Access(ctx)
						}
					}
					if e != nil {
						t.Error(e)
						return
					}
					times[i*rounds+j] = time.Since(start)
				}
			})
		}
		wg.Wait()
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("%s mixed n=%d p95=%s throughput=%.1f/s", kind, len(times), times[len(times)*95/100], float64(len(times))/time.Since(begin).Seconds())
		hits, err := db.ListEvidence(ctx, asset, now)
		must(err)
		if len(hits) != 121 || hits[0].Consumer != "billing" {
			t.Fatalf("unexpected evidence: %d", len(hits))
		}
		must(db.ConfigureStream(ctx, asset, "primary", "", "", true))
		if clients[0].Heartbeat(ctx) == nil {
			t.Fatal("disabled token accepted")
		}
		decide(false)
	}
}
