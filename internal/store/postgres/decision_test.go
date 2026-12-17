//go:build integration

package postgres

import (
	"context"
	"os"
	"schemasync/internal/model"
	"testing"
	"time"
)

func TestMonitoring(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
	id := "integration-" + now.Format("20060102150405.000000")
	asset := "pg://test/" + id
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreateChange(ctx, model.Change{ID: id, AssetURN: asset}))
	cc := model.ChangeConsumer{ChangeID: id, ConsumerName: "billing", Owner: "team", Status: model.StatusNotified}
	must(s.UpsertChangeConsumer(ctx, cc))
	must(s.SetConsumerStatus(ctx, id, "billing", model.StatusMigrated, "", ""))
	must(s.UpsertChangeConsumer(ctx, cc))
	check := func(want bool) {
		t.Helper()
		d, err := s.Decide(ctx, id, time.Hour, 0)
		must(err)
		if d.Pass != want {
			t.Fatalf("decision %+v", d)
		}
	}
	check(false)
	report := Report{Asset: asset, Start: now.Add(-2 * time.Hour), End: now.Add(-time.Minute * 10), Hits: []Hit{}}
	must(s.Import(ctx, report))
	check(false)
	report.Start = now.Add(-time.Minute)
	report.End = now
	must(s.Import(ctx, report))
	check(false)
	report.Start = now.Add(-time.Minute * 10)
	must(s.Import(ctx, report))
	check(true)
	report.Hits = []Hit{{Consumer: "billing", SeenAt: now}}
	must(s.Import(ctx, report))
	check(false)
	must(s.SetConsumerStatus(ctx, id, "billing", model.StatusWaived, "", ""))
	must(s.UpsertChangeConsumer(ctx, cc))
	check(true)
	report.Hits = []Hit{{SeenAt: now}}
	must(s.Import(ctx, report))
	check(false)
}
