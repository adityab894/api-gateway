package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"schemasync/internal/manifest"
)

// ConfigureStream registers, rotates or disables a required telemetry source.
func (s *Store) ConfigureStream(ctx context.Context, asset, source, consumer, secret string, disable bool) error {
	if manifest.ValidateURN(asset) != nil || (!strings.HasPrefix(asset, "api://") && !strings.HasPrefix(asset, "event://")) || !label.MatchString(source) || (consumer != "" && !label.MatchString(consumer)) {
		return fmt.Errorf("invalid asset, source or consumer")
	}
	if !disable && (len(secret) < 32 || strings.TrimSpace(secret) != secret) {
		return fmt.Errorf("set an independent SCHEMASYNC_STREAM_TOKEN of at least 32 random characters")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		action := "stream.configure:"
		if disable {
			action = "stream.disable:"
			tag, err := tx.Exec(ctx, "UPDATE public.telemetry_streams SET token_hash=NULL,sampled_at=NULL,continuous_since=NULL WHERE asset_urn=$1 AND source_name=$2", asset, source)
			if err != nil || tag.RowsAffected() != 1 {
				return fmt.Errorf("could not disable source")
			}
		} else {
			hash := sha256.Sum256([]byte(secret))
			_, err := tx.Exec(ctx, `INSERT INTO public.telemetry_streams(asset_urn,source_name,consumer,token_hash)
 VALUES($1,$2,$3,$4) ON CONFLICT(asset_urn,source_name) DO UPDATE SET
 consumer=$3,token_hash=$4,sampled_at=NULL,continuous_since=NULL
 WHERE (telemetry_streams.consumer,telemetry_streams.token_hash) IS DISTINCT FROM ($3,$4)`, asset, source, consumer, hash[:])
			if err != nil {
				return fmt.Errorf("could not configure source; use a distinct token per source")
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO public.audit_events(change_id,actor,action,after_state)
 SELECT id,session_user,$2,$3 FROM public.changes WHERE asset_urn=$1`, asset, action+source, consumer)
		if err != nil {
			return fmt.Errorf("audit stream: %w", err)
		}
		return nil
	})
}

// OpenIngest connects as an EXECUTE-only login without running migrations.
func OpenIngest(ctx context.Context, dsn string) (*Store, error) { return connect(ctx, dsn) }

// Record authenticates a source and stores one access or heartbeat atomically.
func (s *Store) Record(ctx context.Context, digest [32]byte, kind string, hit bool) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, "SELECT public.ss_record($1,$2,$3)", digest[:], kind, hit).Scan(&ok)
	return ok, err
}
