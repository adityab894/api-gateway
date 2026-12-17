//go:build integration

package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"schemasync/internal/gate"
	"schemasync/internal/model"
)

func TestPostgresStoreIntegration(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}

	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	changeID := "CHG-INT-" + time.Now().UTC().Format("20060102150405")
	asset := "pg://orders-db/public.orders.customer_id"

	if err := st.CreateChange(ctx, model.Change{
		ID:        changeID,
		AssetURN:  asset,
		OldTarget: "customer_id",
		NewTarget: "buyer_id",
		Phase:     model.PhaseExpand,
		Approver:  "adi",
	}); err != nil {
		t.Fatalf("CreateChange: %v", err)
	}

	if err := st.UpsertChangeConsumer(ctx, model.ChangeConsumer{
		ChangeID:     changeID,
		ConsumerName: "billing-service",
		Owner:        "team-billing",
		Status:       model.StatusNotified,
	}); err != nil {
		t.Fatalf("UpsertChangeConsumer: %v", err)
	}

	// Gate must fail before migration.
	ch, err := st.GetChange(ctx, changeID)
	if err != nil {
		t.Fatalf("GetChange: %v", err)
	}
	consumers, err := st.ListChangeConsumers(ctx, changeID)
	if err != nil {
		t.Fatalf("ListChangeConsumers: %v", err)
	}
	dec, err := gate.Evaluate(gate.Input{
		Change:         ch,
		Consumers:      consumers,
		MinQuietWindow: 336 * time.Hour,
	})
	if err != nil {
		t.Fatalf("gate.Evaluate: %v", err)
	}
	if dec.Pass {
		t.Fatal("expected gate to fail while consumer is notified")
	}

	// Transition consumer to migrated and verify audit event was written in same tx.
	if err := st.SetConsumerStatus(ctx, changeID, "billing-service", model.StatusMigrated, "", ""); err != nil {
		t.Fatalf("SetConsumerStatus: %v", err)
	}
	audit, err := st.ListAudit(ctx, changeID)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(audit) < 2 {
		t.Fatalf("expected at least 2 audit events, got %d", len(audit))
	}

	consumers, err = st.ListChangeConsumers(ctx, changeID)
	if err != nil {
		t.Fatalf("ListChangeConsumers: %v", err)
	}
	dec, err = gate.Evaluate(gate.Input{
		Change:         ch,
		Consumers:      consumers,
		MinQuietWindow: 336 * time.Hour,
	})
	if err != nil {
		t.Fatalf("gate.Evaluate: %v", err)
	}
	if !dec.Pass {
		t.Fatalf("expected gate to pass, got reasons: %v", dec.Reasons)
	}
}
