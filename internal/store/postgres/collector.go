package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"schemasync/internal/manifest"
)

// Collect samples one protected counter. Only the registry receives writes.
func Collect(ctx context.Context, registry, source, asset string) error {
	if err := manifest.ValidateURN(asset); err != nil {
		return err
	}
	if source == "" || registry == "" {
		return fmt.Errorf("set SOURCE_DATABASE_URL and DATABASE_URL")
	}
	db, err := connect(ctx, registry)
	if err != nil {
		return fmt.Errorf("registry unavailable")
	}
	defer db.Close()
	return pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		var sampled time.Time
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 9021))", asset); err != nil {
			return fmt.Errorf("lock asset: %w", err)
		}
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&sampled); err != nil {
			return fmt.Errorf("sample clock: %w", err)
		}
		generation, reading, err := readCounter(ctx, source, asset)
		if err != nil {
			return err
		}
		return saveSample(ctx, tx, asset, generation, reading, sampled)
	})
}

func readCounter(ctx context.Context, dsn, asset string) (string, int64, error) {
	src, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", 0, fmt.Errorf("source unavailable")
	}
	defer src.Close(ctx)
	var generation string
	var reading int64
	err = pgx.BeginTxFunc(ctx, src, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT generation,reading FROM public.schemasync_counters
 WHERE asset_urn=$1 AND NOT pg_is_in_recovery() AND NOT EXISTS
 (SELECT 1 FROM pg_roles WHERE rolname=current_user AND (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)) LIMIT 2`, asset)
		if err != nil {
			return err
		}
		_, err = pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (bool, error) { return true, row.Scan(&generation, &reading) })
		return err
	})
	if err != nil || !label.MatchString(generation) || reading < 0 {
		return "", 0, fmt.Errorf("expected one valid source counter on primary with restricted login")
	}
	return generation, reading, nil
}

func saveSample(ctx context.Context, tx pgx.Tx, asset, generation string, reading int64, at time.Time) error {
	var previous int64
	var epoch string
	var last, since time.Time
	err := tx.QueryRow(ctx, `SELECT generation,reading,sampled_at,continuous_since FROM public.counter_state WHERE asset_urn=$1 FOR UPDATE`, asset).Scan(&epoch, &previous, &last, &since)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read checkpoint: %w", err)
	}
	if last.IsZero() || epoch != generation || reading < previous || at.Sub(last) > time.Minute || !at.After(last) {
		since = at
	}
	if !last.IsZero() && reading != previous {
		// The exact caller is unknown. Never infer an exemption from an unattributed count.
		if _, err := tx.Exec(ctx, `INSERT INTO public.evidence(asset_urn,source,seen_at) VALUES($1,'postgres-counter',clock_timestamp())`, asset); err != nil {
			return fmt.Errorf("record counter change: %w", err)
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.counter_state(asset_urn,generation,reading,sampled_at,continuous_since)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(asset_urn) DO UPDATE SET generation=$2,reading=$3,sampled_at=$4,continuous_since=$5`, asset, generation, reading, at, since)
	if err != nil {
		return fmt.Errorf("advance counter: %w", err)
	}
	return nil
}
