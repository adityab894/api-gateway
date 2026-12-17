package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"schemasync/internal/model"
	"schemasync/internal/store"
)

func TestMemoryStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	st := New()

	ch := model.Change{
		ID:        "CHG-0042",
		AssetURN:  "pg://orders-db/public.orders.customer_id",
		OldTarget: "customer_id",
		NewTarget: "buyer_id",
		Phase:     model.PhaseExpand,
	}
	if err := st.CreateChange(ctx, ch); err != nil {
		t.Fatalf("CreateChange: %v", err)
	}

	if err := st.UpsertChangeConsumer(ctx, model.ChangeConsumer{
		ChangeID:     ch.ID,
		ConsumerName: "billing-service",
		Owner:        "team-billing",
		Status:       model.StatusNotified,
	}); err != nil {
		t.Fatalf("UpsertChangeConsumer: %v", err)
	}

	if err := st.SetConsumerStatus(ctx, ch.ID, "billing-service", model.StatusWaived, "", "adi"); err == nil {
		t.Fatal("expected error when setting waived without approver")
	}

	if err := st.SetConsumerStatus(ctx, ch.ID, "billing-service", model.StatusMigrated, "", "adi"); err != nil {
		t.Fatalf("SetConsumerStatus: %v", err)
	}

	audit, err := st.ListAudit(ctx, ch.ID)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(audit) != 2 {
		t.Fatalf("got %d audit events, want 2", len(audit))
	}

	now := time.Now().UTC()
	if err := st.AddEvidence(ctx, model.Evidence{
		AssetURN: ch.AssetURN,
		Consumer: "billing-service",
		Source:   "manifest",
		SeenAt:   now.Add(-1 * time.Hour),
	}); err != nil {
		t.Fatalf("AddEvidence: %v", err)
	}

	evs, err := st.ListEvidence(ctx, ch.AssetURN, now.Add(-2*time.Hour))
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("got %d evidence rows, want 1", len(evs))
	}

	if _, err := st.GetChange(ctx, "MISSING"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
