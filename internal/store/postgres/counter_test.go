//go:build integration

package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"os"
	"schemasync/internal/model"
	"testing"
	"time"
)

func TestCounterContinuity(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC().Add(-time.Second)
	id := fmt.Sprintf("counter-%d", now.UnixNano())
	asset := "pg://demo/" + id
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.CreateChange(ctx, model.Change{ID: id, AssetURN: asset}))
	must(db.UpsertChangeConsumer(ctx, model.ChangeConsumer{ChangeID: id, ConsumerName: "svc", Owner: "demo", Status: model.StatusNotified}))
	must(db.SetConsumerStatus(ctx, id, "svc", model.StatusMigrated, "", ""))
	must(db.Import(ctx, Report{Asset: asset, Start: now.Add(-time.Hour), End: now, Hits: []Hit{}}))
	for _, tc := range []struct {
		age   time.Duration
		value int64
		epoch string
		pass  bool
	}{
		{160, 4, "a", false}, {120, 4, "a", false}, {50, 4, "a", false}, {25, 4, "a", true}, {21, 4, "b", false}, {10, 4, "b", true}, {0, 0, "b", false},
	} {
		must(pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
			return saveSample(ctx, tx, asset, tc.epoch, tc.value, now.Add(-tc.age*time.Second))
		}))
		d, err := db.Decide(ctx, id, 10*time.Second, 0)
		must(err)
		if d.Pass != tc.pass {
			t.Fatalf("sample %+v: %+v", tc, d)
		}
	}
}
