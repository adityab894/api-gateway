package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"regexp"
	"schemasync/internal/gate"
	"schemasync/internal/manifest"
	"schemasync/internal/model"
	"strings"
	"time"
)

// Report is a complete interval from the trusted telemetry aggregator.
type Report struct {
	Asset string    `json:"asset"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Hits  []Hit     `json:"hits"`
}

// Hit identifies one old-asset reference without retaining query text.
type Hit struct {
	Consumer string    `json:"consumer"`
	QueryID  string    `json:"query_id"`
	SeenAt   time.Time `json:"seen_at"`
}

var label = regexp.MustCompile(`^[a-zA-Z0-9_.:@/-]{1,160}$`)

func (r Report) validate(now time.Time) error {
	if err := manifest.ValidateURN(r.Asset); err != nil {
		return err
	}
	if r.Start.IsZero() || !r.Start.Before(r.End) || r.End.After(now) || r.Hits == nil {
		return fmt.Errorf("provide a completed interval and explicit hits array")
	}
	for i, h := range r.Hits {
		if h.SeenAt.Before(r.Start) || h.SeenAt.After(r.End) || (h.Consumer != "" && !label.MatchString(h.Consumer)) || (h.QueryID != "" && !label.MatchString(h.QueryID)) {
			return fmt.Errorf("invalid identifier or timestamp at hit %d", i)
		}
	}
	return nil
}

// Import commits the references and their monitoring coverage together.
func (s *Store) Import(ctx context.Context, r Report) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var now time.Time
		if err := tx.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
			return fmt.Errorf("read database time: %w", err)
		}
		if err := r.validate(now); err != nil {
			return err
		}
		if len(r.Hits) > 0 {
			_, err := tx.CopyFrom(ctx, pgx.Identifier{"evidence"}, []string{"asset_urn", "consumer", "source", "query_id", "seen_at"}, pgx.CopyFromSlice(len(r.Hits), func(i int) ([]any, error) {
				h := r.Hits[i]
				return []any{r.Asset, h.Consumer, "aggregator", h.QueryID, h.SeenAt}, nil
			}))
			if err != nil {
				return fmt.Errorf("store hits: %w", err)
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO monitoring(asset_urn,coverage) VALUES($1,tstzmultirange(tstzrange($2,$3,'[]')))
 ON CONFLICT(asset_urn) DO UPDATE SET coverage=monitoring.coverage + EXCLUDED.coverage`, r.Asset, r.Start, r.End)
		if err != nil {
			return fmt.Errorf("record coverage: %w", err)
		}
		return nil
	})
}

// Decide reads the registry and observations from one consistent snapshot.
// Decisions are as of the last complete sample, at most one minute old.
func (s *Store) Decide(ctx context.Context, id string, minimum, window time.Duration) (model.GateDecision, error) {
	var d model.GateDecision
	if window == 0 {
		window = minimum
	}
	if minimum <= 0 || window < minimum || strings.TrimSpace(id) == "" {
		return d, fmt.Errorf("invalid change or window")
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		reader := Store{reader: tx}
		ch, err := reader.GetChange(ctx, id)
		if err != nil {
			return err
		}
		consumers, err := reader.ListChangeConsumers(ctx, id)
		if err != nil {
			return err
		}
		d, _, _, err = decision(ctx, tx, ch, consumers, minimum, window)
		return err
	})
	return d, err
}

func decision(ctx context.Context, tx pgx.Tx, ch model.Change, consumers []model.ChangeConsumer, minimum, window time.Duration) (model.GateDecision, *time.Time, bool, error) {
	var now time.Time
	var end, start *time.Time
	if err := tx.QueryRow(ctx, `SELECT now(), CASE WHEN lower($1::text) ~ '^(api|event)://' THEN s.sampled_at
 ELSE coalesce(c.sampled_at,upper(m.coverage)) END,
 CASE WHEN lower($1::text) ~ '^(api|event)://' THEN s.continuous_since ELSE c.continuous_since END
 FROM (VALUES ($1::text)) AS a(asset_urn)
 LEFT JOIN public.ss_stream_coverage s USING(asset_urn)
 LEFT JOIN counter_state c USING(asset_urn)
 LEFT JOIN monitoring m USING(asset_urn)`, ch.AssetURN).Scan(&now, &end, &start); err != nil {
		return model.GateDecision{}, nil, false, fmt.Errorf("read monitoring time: %w", err)
	}
	asOf := now
	covered := false
	if end != nil && !end.After(now) && now.Sub(*end) <= time.Minute {
		asOf = *end
		if start != nil {
			covered = !start.After(asOf.Add(-window))
		} else if err := tx.QueryRow(ctx, `SELECT coverage @> tstzrange($2,$3,'[]') FROM monitoring WHERE asset_urn=$1`, ch.AssetURN, asOf.Add(-window), asOf).Scan(&covered); err != nil {
			return model.GateDecision{}, nil, false, fmt.Errorf("check coverage: %w", err)
		}
	}
	evidence, err := latestReferences(ctx, tx, ch.AssetURN, asOf.Add(-window))
	if err != nil {
		return model.GateDecision{}, nil, false, err
	}
	d, err := gate.Evaluate(gate.Input{Change: ch, Consumers: consumers, Evidence: evidence, QuietWindow: window, MinQuietWindow: minimum, Now: asOf})
	if !covered {
		d.Pass = false
		d.Reasons = append(d.Reasons, "monitoring coverage is missing, incomplete, or over 60 seconds old")
	}
	return d, end, covered, err
}

// Keep a high-volume client from filling server memory with repeated references.
func latestReferences(ctx context.Context, tx pgx.Tx, asset string, since time.Time) ([]model.Evidence, error) {
	rows, err := tx.Query(ctx, `SELECT consumer,max(seen_at),count(*) FROM evidence
 WHERE asset_urn=$1 AND seen_at >= $2 GROUP BY consumer LIMIT 10001`, asset, since)
	if err != nil {
		return nil, fmt.Errorf("query recent references: %w", err)
	}
	defer rows.Close()
	var out []model.Evidence
	for rows.Next() {
		if len(out) >= 10000 {
			return nil, fmt.Errorf("too many distinct consumers")
		}
		ev := model.Evidence{AssetURN: asset}
		if err := rows.Scan(&ev.Consumer, &ev.SeenAt, &ev.Occurrences); err != nil {
			return nil, fmt.Errorf("read reference: %w", err)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Probe counts registered assets without fresh telemetry.
func (s *Store) Probe(ctx context.Context) (int64, error) {
	var stale int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM (
 SELECT DISTINCT asset_urn FROM changes
 ) a LEFT JOIN counter_state c USING(asset_urn) LEFT JOIN monitoring m USING(asset_urn)
 LEFT JOIN public.ss_stream_coverage s USING(asset_urn)
 WHERE (CASE WHEN lower(a.asset_urn) ~ '^(api|event)://' THEN s.sampled_at ELSE coalesce(c.sampled_at,upper(m.coverage)) END BETWEEN now()-interval '60 seconds' AND now()) IS NOT TRUE`).Scan(&stale)
	return stale, err
}
