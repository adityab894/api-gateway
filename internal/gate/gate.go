// Package gate implements the contract-step gate evaluation rules.
package gate

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"schemasync/internal/model"
)

// Input holds all data needed to evaluate the contract gate for a Change.
type Input struct {
	Change         model.Change
	Consumers      []model.ChangeConsumer
	Evidence       []model.Evidence
	QuietWindow    time.Duration
	MinQuietWindow time.Duration
	Now            time.Time
}

// Evaluate applies the non-negotiable gate rules and returns a GateDecision.
// An error is returned if the requested quiet window is shorter than MinQuietWindow
// or if MinQuietWindow is invalid.
func Evaluate(in Input) (model.GateDecision, error) {
	if in.MinQuietWindow <= 0 {
		return model.GateDecision{}, fmt.Errorf("server minimum quiet window must be positive, got %s", in.MinQuietWindow)
	}
	qw := in.QuietWindow
	if qw == 0 {
		qw = in.MinQuietWindow
	}
	if qw < in.MinQuietWindow {
		return model.GateDecision{}, fmt.Errorf("requested quiet window %s is shorter than server minimum %s", qw, in.MinQuietWindow)
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.Add(-qw)

	decision := model.GateDecision{
		ChangeID:    in.Change.ID,
		QuietWindow: qw,
		EvaluatedAt: now,
	}

	if len(in.Consumers) == 0 {
		decision.Reasons = []string{"no consumers registered for change"}
		return decision, nil
	}

	sortedConsumers := make([]model.ChangeConsumer, len(in.Consumers))
	copy(sortedConsumers, in.Consumers)
	sort.Slice(sortedConsumers, func(i, j int) bool {
		return sortedConsumers[i].ConsumerName < sortedConsumers[j].ConsumerName
	})

	byName := make(map[string]model.ChangeConsumer, len(sortedConsumers))
	var reasons []string

	for _, c := range sortedConsumers {
		byName[c.ConsumerName] = c
		switch c.Status {
		case model.StatusMigrated:
			// Valid status; still checked against quiet-window evidence below.
		case model.StatusExempt, model.StatusWaived:
			if strings.TrimSpace(c.Approver) == "" {
				reasons = append(reasons, fmt.Sprintf("consumer %s is %s without a named approver", c.ConsumerName, c.Status))
			}
		default:
			reasons = append(reasons, fmt.Sprintf("consumer %s has status %s (owner: %s)", c.ConsumerName, c.Status, c.Owner))
		}
	}

	// Track latest sighting per offending source/consumer for deterministic reporting.
	migratedHits := make(map[string]time.Time)
	unregisteredHits := make(map[string]time.Time)
	var unattributedCount int
	var latestUnattributed time.Time

	for _, ev := range in.Evidence {
		if ev.AssetURN != in.Change.AssetURN {
			continue
		}
		if ev.SeenAt.Before(cutoff) {
			continue
		}

		name := strings.TrimSpace(ev.Consumer)
		if name == "" {
			unattributedCount += max(1, ev.Occurrences)
			if ev.SeenAt.After(latestUnattributed) {
				latestUnattributed = ev.SeenAt
			}
			continue
		}

		c, registered := byName[name]
		if !registered {
			if prev, ok := unregisteredHits[name]; !ok || ev.SeenAt.After(prev) {
				unregisteredHits[name] = ev.SeenAt
			}
			continue
		}

		if c.Status == model.StatusMigrated {
			if prev, ok := migratedHits[name]; !ok || ev.SeenAt.After(prev) {
				migratedHits[name] = ev.SeenAt
			}
		}
	}

	for _, name := range sortedKeys(migratedHits) {
		reasons = append(reasons, fmt.Sprintf("consumer %s is marked migrated but accessed %s at %s within quiet window",
			name, in.Change.AssetURN, migratedHits[name].UTC().Format(time.RFC3339)))
	}
	for _, name := range sortedKeys(unregisteredHits) {
		reasons = append(reasons, fmt.Sprintf("unregistered consumer %s accessed %s at %s within quiet window",
			name, in.Change.AssetURN, unregisteredHits[name].UTC().Format(time.RFC3339)))
	}
	if unattributedCount > 0 {
		reasons = append(reasons, fmt.Sprintf("%d unattributed access(es) to %s within quiet window (latest: %s)",
			unattributedCount, in.Change.AssetURN, latestUnattributed.UTC().Format(time.RFC3339)))
	}

	decision.Reasons = reasons
	decision.Pass = len(reasons) == 0
	return decision, nil
}

func sortedKeys(m map[string]time.Time) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
