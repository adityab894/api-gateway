// Package store defines the persistence interface for SchemaSync.
package store

import (
	"context"
	"errors"
	"time"

	"schemasync/internal/model"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("not found")

// Store defines fine-grained persistence operations for changes, consumers,
// evidence, and audit events.
type Store interface {
	CreateChange(ctx context.Context, ch model.Change) error
	GetChange(ctx context.Context, id string) (model.Change, error)
	ListChanges(ctx context.Context) ([]model.Change, error)
	UpsertChangeConsumer(ctx context.Context, cc model.ChangeConsumer) error
	ListChangeConsumers(ctx context.Context, changeID string) ([]model.ChangeConsumer, error)
	SetConsumerStatus(ctx context.Context, changeID, consumerName string, status model.ConsumerStatus, approver, actor string) error
	AddEvidence(ctx context.Context, ev model.Evidence) error
	ListEvidence(ctx context.Context, assetURN string, since time.Time) ([]model.Evidence, error)
	AppendAudit(ctx context.Context, ev model.AuditEvent) error
	ListAudit(ctx context.Context, changeID string) ([]model.AuditEvent, error)
}
