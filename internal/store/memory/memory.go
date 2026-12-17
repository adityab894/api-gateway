// Package memory implements an in-memory Store for unit tests.
package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"schemasync/internal/model"
	"schemasync/internal/store"
)

// Store is a thread-safe in-memory implementation of store.Store.
type Store struct {
	mu        sync.RWMutex
	changes   map[string]model.Change
	consumers map[string]map[string]model.ChangeConsumer
	evidence  []model.Evidence
	audit     []model.AuditEvent
	nextID    int64
}

// New returns an initialized in-memory Store.
func New() *Store {
	return &Store{
		changes:   make(map[string]model.Change),
		consumers: make(map[string]map[string]model.ChangeConsumer),
	}
}

// CreateChange inserts a new Change and records an audit event.
func (s *Store) CreateChange(_ context.Context, ch model.Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.changes[ch.ID]; exists {
		return fmt.Errorf("create change %s: already exists", ch.ID)
	}
	if ch.CreatedAt.IsZero() {
		ch.CreatedAt = time.Now().UTC()
	}
	if ch.Phase == "" {
		ch.Phase = model.PhaseExpand
	}
	s.changes[ch.ID] = ch
	s.consumers[ch.ID] = make(map[string]model.ChangeConsumer)
	s.appendAuditLocked(model.AuditEvent{
		ChangeID:  ch.ID,
		Actor:     ch.Approver,
		Action:    "change.create",
		After:     fmt.Sprintf("%s (%s -> %s)", ch.AssetURN, ch.OldTarget, ch.NewTarget),
		CreatedAt: ch.CreatedAt,
	})
	return nil
}

// GetChange returns a Change by ID or store.ErrNotFound.
func (s *Store) GetChange(_ context.Context, id string) (model.Change, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ch, ok := s.changes[id]
	if !ok {
		return model.Change{}, fmt.Errorf("get change %s: %w", id, store.ErrNotFound)
	}
	return ch, nil
}

// ListChanges returns all changes ordered by creation time then ID.
func (s *Store) ListChanges(_ context.Context) ([]model.Change, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.Change, 0, len(s.changes))
	for _, ch := range s.changes {
		out = append(out, ch)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// UpsertChangeConsumer registers or updates a consumer for a Change.
func (s *Store) UpsertChangeConsumer(_ context.Context, cc model.ChangeConsumer) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.changes[cc.ChangeID]; !ok {
		return fmt.Errorf("upsert consumer %s on %s: %w", cc.ConsumerName, cc.ChangeID, store.ErrNotFound)
	}
	if cc.Status == "" {
		cc.Status = model.StatusUnknown
	}
	if !cc.Status.IsValid() {
		return fmt.Errorf("invalid consumer status %q", cc.Status)
	}
	if cc.Status.RequiresApprover() && strings.TrimSpace(cc.Approver) == "" {
		return fmt.Errorf("status %s requires a named approver", cc.Status)
	}
	if cc.UpdatedAt.IsZero() {
		cc.UpdatedAt = time.Now().UTC()
	}
	if old, ok := s.consumers[cc.ChangeID][cc.ConsumerName]; ok {
		cc.Status, cc.Approver = old.Status, old.Approver
	}
	s.consumers[cc.ChangeID][cc.ConsumerName] = cc
	return nil
}

// ListChangeConsumers returns all consumers for a Change sorted by ConsumerName.
func (s *Store) ListChangeConsumers(_ context.Context, changeID string) ([]model.ChangeConsumer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	byName, ok := s.consumers[changeID]
	if !ok {
		return nil, fmt.Errorf("list consumers for %s: %w", changeID, store.ErrNotFound)
	}
	out := make([]model.ChangeConsumer, 0, len(byName))
	for _, cc := range byName {
		out = append(out, cc)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ConsumerName < out[j].ConsumerName
	})
	return out, nil
}

// SetConsumerStatus updates a consumer's status and records an audit event atomically.
func (s *Store) SetConsumerStatus(_ context.Context, changeID, consumerName string, status model.ConsumerStatus, approver, actor string) error {
	if !status.IsValid() {
		return fmt.Errorf("invalid consumer status %q", status)
	}
	if status.RequiresApprover() && strings.TrimSpace(approver) == "" {
		return fmt.Errorf("status %s requires a named approver", status)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	byName, ok := s.consumers[changeID]
	if !ok {
		return fmt.Errorf("set consumer status %s/%s: %w", changeID, consumerName, store.ErrNotFound)
	}
	cc, ok := byName[consumerName]
	if !ok {
		return fmt.Errorf("set consumer status %s/%s: %w", changeID, consumerName, store.ErrNotFound)
	}

	before := string(cc.Status)
	cc.Status = status
	cc.Approver = approver
	cc.UpdatedAt = time.Now().UTC()
	byName[consumerName] = cc

	s.appendAuditLocked(model.AuditEvent{
		ChangeID:  changeID,
		Actor:     actor,
		Action:    "consumer.status:" + consumerName,
		Before:    before,
		After:     string(status),
		CreatedAt: cc.UpdatedAt,
	})
	return nil
}

// AddEvidence appends an Evidence record.
func (s *Store) AddEvidence(_ context.Context, ev model.Evidence) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nextID++
	ev.ID = s.nextID
	if ev.SeenAt.IsZero() {
		ev.SeenAt = time.Now().UTC()
	}
	s.evidence = append(s.evidence, ev)
	return nil
}

// ListEvidence returns evidence for assetURN seen at or after since.
func (s *Store) ListEvidence(_ context.Context, assetURN string, since time.Time) ([]model.Evidence, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []model.Evidence
	for _, ev := range s.evidence {
		if ev.AssetURN != assetURN {
			continue
		}
		if !since.IsZero() && ev.SeenAt.Before(since) {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
}

// AppendAudit appends an AuditEvent.
func (s *Store) AppendAudit(_ context.Context, ev model.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.appendAuditLocked(ev)
	return nil
}

// ListAudit returns all audit events for changeID in chronological order.
func (s *Store) ListAudit(_ context.Context, changeID string) ([]model.AuditEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []model.AuditEvent
	for _, ev := range s.audit {
		if ev.ChangeID == changeID {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (s *Store) appendAuditLocked(ev model.AuditEvent) {
	s.nextID++
	ev.ID = s.nextID
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	s.audit = append(s.audit, ev)
}
