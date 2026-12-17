// Package postgres implements store.Store backed by PostgreSQL using pgx/v5.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"schemasync/internal/model"
	"schemasync/internal/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store implements store.Store on PostgreSQL.
type Store struct {
	reader interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
		QueryRow(context.Context, string, ...any) pgx.Row
	}
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL using databaseURL and runs embedded forward-only migrations.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	s, err := connect(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// OpenReader verifies that the gate can read the migrated schema without DDL privileges.
func OpenReader(ctx context.Context, databaseURL string) (*Store, error) {
	s, err := connect(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, `SELECT c.id,cc.status,e.seen_at,m.coverage FROM changes c,change_consumers cc,evidence e,monitoring m,counter_state,public.ss_stream_coverage LIMIT 0`); err != nil {
		s.Close()
		return nil, fmt.Errorf("check registry schema: %w", err)
	}
	return s, nil
}
func connect(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, fmt.Errorf("open postgres store: DATABASE_URL is empty")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL connection settings")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Store{pool: pool, reader: pool}, nil
}

// Close releases the underlying connection pool.
func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("start migrations: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1877894312)"); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	_, err = tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`)
	if err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version := entry.Name()
		var exists bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if exists {
			continue
		}

		sqlBytes, err := fs.ReadFile(migrationsFS, "migrations/"+version)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}

		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("execute migration %s: %w", version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", version, err)
		}
	}
	return tx.Commit(ctx)
}

// CreateChange inserts a new Change and writes an audit event in the same transaction.
func (s *Store) CreateChange(ctx context.Context, ch model.Change) error {
	if ch.Phase == "" {
		ch.Phase = model.PhaseExpand
	}
	if ch.CreatedAt.IsZero() {
		ch.CreatedAt = time.Now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin create change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		INSERT INTO changes (id, asset_urn, old_target, new_target, phase, approver, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, ch.ID, ch.AssetURN, ch.OldTarget, ch.NewTarget, string(ch.Phase), ch.Approver, ch.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert change %s: %w", ch.ID, err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO audit_events (change_id, actor, action, before_state, after_state, created_at)
		VALUES ($1, session_user, $2, $3, $4, $5)
	`, ch.ID, "change.create", "", fmt.Sprintf("%s (%s -> %s)", ch.AssetURN, ch.OldTarget, ch.NewTarget), ch.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert audit for change %s: %w", ch.ID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit create change %s: %w", ch.ID, err)
	}
	return nil
}

// GetChange returns a Change by ID or store.ErrNotFound.
func (s *Store) GetChange(ctx context.Context, id string) (model.Change, error) {
	var ch model.Change
	var phase string
	err := s.reader.QueryRow(ctx, `
		SELECT id, asset_urn, old_target, new_target, phase, approver, created_at
		FROM changes
		WHERE id = $1
	`, id).Scan(&ch.ID, &ch.AssetURN, &ch.OldTarget, &ch.NewTarget, &phase, &ch.Approver, &ch.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Change{}, fmt.Errorf("get change %s: %w", id, store.ErrNotFound)
		}
		return model.Change{}, fmt.Errorf("get change %s: %w", id, err)
	}
	ch.Phase = model.Phase(phase)
	return ch, nil
}

// ListChanges returns all changes ordered by creation time then ID.
func (s *Store) ListChanges(ctx context.Context) ([]model.Change, error) {
	rows, err := s.reader.Query(ctx, `
		SELECT id, asset_urn, old_target, new_target, phase, approver, created_at
		FROM changes
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	defer rows.Close()

	var out []model.Change
	for rows.Next() {
		var ch model.Change
		var phase string
		if err := rows.Scan(&ch.ID, &ch.AssetURN, &ch.OldTarget, &ch.NewTarget, &phase, &ch.Approver, &ch.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan change: %w", err)
		}
		ch.Phase = model.Phase(phase)
		out = append(out, ch)
	}
	return out, rows.Err()
}

// UpsertChangeConsumer refreshes metadata and preserves existing status and approval.
func (s *Store) UpsertChangeConsumer(ctx context.Context, cc model.ChangeConsumer) error {
	if cc.Status == "" {
		cc.Status = model.StatusUnknown
	}
	if !cc.Status.IsValid() {
		return fmt.Errorf("invalid consumer status %q", cc.Status)
	}
	if (cc.Status != model.StatusNotified && cc.Status != model.StatusUnknown) || cc.Approver != "" {
		return fmt.Errorf("register pending consumers only; use consumer status for transitions")
	}
	if cc.UpdatedAt.IsZero() {
		cc.UpdatedAt = time.Now().UTC()
	}

	_, err := s.pool.Exec(ctx, `
		WITH registered AS (INSERT INTO change_consumers (change_id, consumer_name, owner, repo, status, approver, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (change_id, consumer_name) DO UPDATE
		SET owner = EXCLUDED.owner,
		    repo = EXCLUDED.repo,
		    
		    updated_at = EXCLUDED.updated_at
 WHERE (change_consumers.owner,change_consumers.repo) IS DISTINCT FROM (EXCLUDED.owner,EXCLUDED.repo)
 RETURNING change_id,consumer_name,status,approver,owner)
 INSERT INTO audit_events(change_id,actor,action,after_state)
 SELECT change_id,session_user,'consumer.register:' || consumer_name,json_build_object('status',status,'approver',approver,'owner',owner)::text FROM registered
	`, cc.ChangeID, cc.ConsumerName, cc.Owner, cc.Repo, string(cc.Status), cc.Approver, cc.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert consumer %s on %s: %w", cc.ConsumerName, cc.ChangeID, err)
	}
	return nil
}

// ListChangeConsumers returns all consumers for a Change ordered by consumer_name.
func (s *Store) ListChangeConsumers(ctx context.Context, changeID string) ([]model.ChangeConsumer, error) {
	rows, err := s.reader.Query(ctx, `
		SELECT change_id, consumer_name, owner, repo, status, approver, updated_at
		FROM change_consumers
		WHERE change_id = $1
		ORDER BY consumer_name ASC
	`, changeID)
	if err != nil {
		return nil, fmt.Errorf("list consumers for %s: %w", changeID, err)
	}
	defer rows.Close()

	var out []model.ChangeConsumer
	for rows.Next() {
		var cc model.ChangeConsumer
		var status string
		if err := rows.Scan(&cc.ChangeID, &cc.ConsumerName, &cc.Owner, &cc.Repo, &status, &cc.Approver, &cc.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan consumer: %w", err)
		}
		cc.Status = model.ConsumerStatus(status)
		out = append(out, cc)
	}
	return out, rows.Err()
}

// Transition uses the login identity and requires only EXECUTE on ss_status.
func Transition(ctx context.Context, dsn, id, name string, status model.ConsumerStatus) error {
	s, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.SetConsumerStatus(ctx, id, name, status, "", "")
}

// SetConsumerStatus derives the actor and approver from the authenticated session.
func (s *Store) SetConsumerStatus(ctx context.Context, id, name string, status model.ConsumerStatus, approver, actor string) error {
	if !status.IsValid() || approver != "" || actor != "" {
		return fmt.Errorf("use a valid status without self-asserted actor or approver")
	}
	_, err := s.pool.Exec(ctx, "SELECT public.ss_status($1,$2,$3)", id, name, string(status))
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "P0002" {
		return fmt.Errorf("transition: %w", store.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("transition: %w", err)
	}
	return nil
}

// AddEvidence inserts an Evidence record.
func (s *Store) AddEvidence(ctx context.Context, ev model.Evidence) error {
	if ev.SeenAt.IsZero() {
		ev.SeenAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO evidence (asset_urn, consumer, source, query_id, seen_at)
		VALUES ($1, $2, $3, $4, $5)
	`, ev.AssetURN, ev.Consumer, ev.Source, ev.QueryID, ev.SeenAt)
	if err != nil {
		return fmt.Errorf("insert evidence: %w", err)
	}
	return nil
}

// ListEvidence returns evidence for assetURN seen at or after since.
func (s *Store) ListEvidence(ctx context.Context, assetURN string, since time.Time) ([]model.Evidence, error) {
	rows, err := s.reader.Query(ctx, `
		SELECT id, asset_urn, consumer, source, query_id, seen_at
		FROM evidence
		WHERE asset_urn = $1 AND seen_at >= $2
		ORDER BY seen_at DESC, id DESC
	`, assetURN, since)
	if err != nil {
		return nil, fmt.Errorf("list evidence: %w", err)
	}
	defer rows.Close()

	var out []model.Evidence
	for rows.Next() {
		var ev model.Evidence
		if err := rows.Scan(&ev.ID, &ev.AssetURN, &ev.Consumer, &ev.Source, &ev.QueryID, &ev.SeenAt); err != nil {
			return nil, fmt.Errorf("scan evidence: %w", err)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// AppendAudit inserts an AuditEvent.
func (s *Store) AppendAudit(ctx context.Context, ev model.AuditEvent) error {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_events (change_id, actor, action, before_state, after_state, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, ev.ChangeID, ev.Actor, ev.Action, ev.Before, ev.After, ev.CreatedAt)
	if err != nil {
		return fmt.Errorf("append audit: %w", err)
	}
	return nil
}

// ListAudit returns all audit events for changeID in chronological order.
func (s *Store) ListAudit(ctx context.Context, changeID string) ([]model.AuditEvent, error) {
	rows, err := s.reader.Query(ctx, `
		SELECT id, change_id, actor, action, before_state, after_state, created_at
		FROM audit_events
		WHERE change_id = $1
		ORDER BY id ASC
	`, changeID)
	if err != nil {
		return nil, fmt.Errorf("list audit for %s: %w", changeID, err)
	}
	defer rows.Close()

	var out []model.AuditEvent
	for rows.Next() {
		var ev model.AuditEvent
		if err := rows.Scan(&ev.ID, &ev.ChangeID, &ev.Actor, &ev.Action, &ev.Before, &ev.After, &ev.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan audit: %w", err)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
