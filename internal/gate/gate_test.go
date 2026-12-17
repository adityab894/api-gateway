package gate

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"schemasync/internal/model"
)

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	minQW := 336 * time.Hour // 14 days
	asset := "pg://orders-db/public.orders.customer_id"
	change := model.Change{
		ID:        "CHG-0042",
		AssetURN:  asset,
		OldTarget: "customer_id",
		NewTarget: "buyer_id",
		Phase:     model.PhaseContract,
	}

	tests := []struct {
		name        string
		in          Input
		wantPass    bool
		wantErr     string
		wantReasons []string
	}{
		{
			name: "empty registry never passes",
			in: Input{
				Change:         change,
				Consumers:      nil,
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"no consumers registered for change"},
		},
		{
			name: "rejects quiet window shorter than minimum",
			in: Input{
				Change:         change,
				Consumers:      []model.ChangeConsumer{{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated}},
				QuietWindow:    1 * time.Hour,
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantErr: "shorter than server minimum",
		},
		{
			name: "all migrated and quiet passes",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated},
					{ConsumerName: "invoicing", Owner: "team-i", Status: model.StatusExempt, Approver: "alice"},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "billing", SeenAt: now.Add(-minQW - time.Second)},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass: true,
		},
		{
			name: "boundary at exactly the cutoff fails for migrated consumer",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "billing", SeenAt: now.Add(-minQW)},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"consumer billing is marked migrated but accessed"},
		},
		{
			name: "waived consumer with approver and evidence passes",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "legacy-bi", Owner: "team-data", Status: model.StatusWaived, Approver: "bob"},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "legacy-bi", SeenAt: now.Add(-1 * time.Hour)},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass: true,
		},
		{
			name: "waived consumer without approver fails",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "legacy-bi", Owner: "team-data", Status: model.StatusWaived},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"consumer legacy-bi is waived without a named approver"},
		},
		{
			name: "unregistered consumer in quiet window fails",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "legacy_cron", SeenAt: now.Add(-2 * time.Hour)},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"unregistered consumer legacy_cron accessed"},
		},
		{
			name: "unattributed access in quiet window fails",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "", Source: "pgstats", SeenAt: now.Add(-5 * time.Minute)},
				},
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"1 unattributed access(es)"},
		},
		{
			name: "caller may lengthen quiet window",
			in: Input{
				Change: change,
				Consumers: []model.ChangeConsumer{
					{ConsumerName: "billing", Owner: "team-b", Status: model.StatusMigrated},
				},
				Evidence: []model.Evidence{
					{AssetURN: asset, Consumer: "billing", SeenAt: now.Add(-400 * time.Hour)},
				},
				QuietWindow:    720 * time.Hour,
				MinQuietWindow: minQW,
				Now:            now,
			},
			wantPass:    false,
			wantReasons: []string{"consumer billing is marked migrated but accessed"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dec, err := Evaluate(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if dec.Pass != tc.wantPass {
				t.Fatalf("Pass = %v, want %v (reasons: %v)", dec.Pass, tc.wantPass, dec.Reasons)
			}
			for _, sub := range tc.wantReasons {
				found := false
				for _, r := range dec.Reasons {
					if strings.Contains(r, sub) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected reason containing %q, got %v", sub, dec.Reasons)
				}
			}
		})
	}
}

func TestEvaluateDeterministicOrdering(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	change := model.Change{ID: "CHG-1", AssetURN: "pg://db/public.t.c"}

	var consumers []model.ChangeConsumer
	for i := 25; i >= 1; i-- {
		consumers = append(consumers, model.ChangeConsumer{
			ConsumerName: fmt.Sprintf("svc-%02d", i),
			Owner:        "team-x",
			Status:       model.StatusNotified,
		})
	}

	first, err := Evaluate(Input{
		Change:         change,
		Consumers:      consumers,
		MinQuietWindow: 336 * time.Hour,
		Now:            now,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reverse slice and re-evaluate; output must be identical.
	reversed := make([]model.ChangeConsumer, len(consumers))
	for i := range consumers {
		reversed[i] = consumers[len(consumers)-1-i]
	}
	second, err := Evaluate(Input{
		Change:         change,
		Consumers:      reversed,
		MinQuietWindow: 336 * time.Hour,
		Now:            now,
	})
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(first.Reasons, second.Reasons) {
		t.Fatalf("non-deterministic reasons:\nfirst:  %v\nsecond: %v", first.Reasons, second.Reasons)
	}
}
