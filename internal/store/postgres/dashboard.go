package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"schemasync/internal/model"
)

// Snapshot groups a gate decision with the data visible to the same transaction.
type Snapshot struct {
	Changes   []model.Change         `json:"changes"`
	Change    model.Change           `json:"change"`
	Consumers []model.ChangeConsumer `json:"consumers"`
	Decision  model.GateDecision     `json:"gate"`
	Through   *time.Time             `json:"through"`
	Covered   bool                   `json:"covered"`
	Now       time.Time              `json:"now"`
	History   []model.AuditEvent     `json:"history"`
	Recent    []model.Evidence       `json:"recent"`
	Hourly    [24]int64              `json:"hourly"`
}

// Dashboard loads the latest change by default. The cursor pages through older audit entries.
func (s *Store) Dashboard(ctx context.Context, id string, minimum time.Duration, before int64) (Snapshot, error) {
	var v Snapshot
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		r := Store{reader: tx}
		var err error
		if err = tx.QueryRow(ctx, "SELECT now()").Scan(&v.Now); err != nil {
			return err
		}
		v.Changes, err = r.ListChanges(ctx)
		if err != nil || len(v.Changes) == 0 {
			return err
		}
		if id == "" {
			id = v.Changes[len(v.Changes)-1].ID
		}
		v.Change, err = r.GetChange(ctx, id)
		if err != nil {
			return err
		}
		v.Consumers, err = r.ListChangeConsumers(ctx, id)
		if err != nil {
			return err
		}
		v.Decision, v.Through, v.Covered, err = decision(ctx, tx, v.Change, v.Consumers, minimum, minimum)
		if err != nil {
			return err
		}
		return v.activity(ctx, tx, before)
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("dashboard: %w", err)
	}
	return v, nil
}

func (v *Snapshot) activity(ctx context.Context, tx pgx.Tx, before int64) error {
	rows, err := tx.Query(ctx, `SELECT id,change_id,actor,action,before_state,after_state,created_at
 FROM audit_events WHERE change_id=$1 AND ($2::bigint=0 OR id<$2) ORDER BY id DESC LIMIT 50`, v.Change.ID, before)
	if err != nil {
		return err
	}
	v.History, err = pgx.CollectRows(rows, pgx.RowToStructByPos[model.AuditEvent])
	if err != nil {
		return err
	}
	rows, err = tx.Query(ctx, `SELECT id,consumer,source,seen_at FROM evidence WHERE asset_urn=$1 ORDER BY seen_at DESC,id DESC LIMIT 50`, v.Change.AssetURN)
	if err != nil {
		return err
	}
	v.Recent, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Evidence, error) {
		var ev model.Evidence
		err := row.Scan(&ev.ID, &ev.Consumer, &ev.Source, &ev.SeenAt)
		return ev, err
	})
	if err != nil {
		return err
	}
	rows, err = tx.Query(ctx, `SELECT floor(extract(epoch FROM (now()-seen_at))/3600)::int,count(*)
 FROM evidence WHERE asset_urn=$1 AND seen_at>now()-interval '24 hours' AND seen_at<=now() GROUP BY 1`, v.Change.AssetURN)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var age int
		var count int64
		if err = rows.Scan(&age, &count); err != nil {
			return err
		}
		if age >= 0 && age < 24 {
			v.Hourly[23-age] = count
		}
	}
	return rows.Err()
}
