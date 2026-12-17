// Package model defines the core domain types for SchemaSync.
package model

import "time"

// Phase represents the expand-migrate-contract lifecycle stage of a change.
type Phase string

const (
	// PhaseExpand adds the new target alongside the old target.
	PhaseExpand Phase = "expand"
	// PhaseMigrate tracks consumers moving from old to new target.
	PhaseMigrate Phase = "migrate"
	// PhaseContract removes the old target once all consumers are done.
	PhaseContract Phase = "contract"
)

// ConsumerStatus represents a consumer's migration state for a given change.
type ConsumerStatus string

const (
	// StatusUnknown indicates a consumer whose status is not yet confirmed.
	StatusUnknown ConsumerStatus = "unknown"
	// StatusNotified indicates the consumer owner has been notified.
	StatusNotified ConsumerStatus = "notified"
	// StatusAcknowledged indicates the consumer owner acknowledged the change.
	StatusAcknowledged ConsumerStatus = "acknowledged"
	// StatusMigrating indicates migration work is in progress.
	StatusMigrating ConsumerStatus = "migrating"
	// StatusMigrated indicates the consumer no longer depends on the old asset.
	StatusMigrated ConsumerStatus = "migrated"
	// StatusExempt indicates the consumer is permanently exempt with approval.
	StatusExempt ConsumerStatus = "exempt"
	// StatusWaived indicates the consumer is temporarily waived with approval.
	StatusWaived ConsumerStatus = "waived"
)

// IsValid reports whether s is a recognized ConsumerStatus.
func (s ConsumerStatus) IsValid() bool {
	switch s {
	case StatusUnknown, StatusNotified, StatusAcknowledged,
		StatusMigrating, StatusMigrated, StatusExempt, StatusWaived:
		return true
	default:
		return false
	}
}

// RequiresApprover reports whether s requires a named approver.
func (s ConsumerStatus) RequiresApprover() bool {
	return s == StatusExempt || s == StatusWaived
}

// Change represents one planned schema change to an asset.
type Change struct {
	ID        string    `json:"id"`
	AssetURN  string    `json:"asset_urn"`
	OldTarget string    `json:"old_target"`
	NewTarget string    `json:"new_target"`
	Phase     Phase     `json:"phase"`
	Approver  string    `json:"approver,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ChangeConsumer tracks a single consumer's status for a specific change.
type ChangeConsumer struct {
	ChangeID     string         `json:"change_id"`
	ConsumerName string         `json:"consumer_name"`
	Owner        string         `json:"owner"`
	Repo         string         `json:"repo,omitempty"`
	Status       ConsumerStatus `json:"status"`
	Approver     string         `json:"approver,omitempty"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

// Evidence records an observed reference to an asset by a consumer or source.
// Raw SQL text, bind values, and row data are never stored.
type Evidence struct {
	// Occurrences is the count represented by an aggregate read. Zero denotes an individual event.
	Occurrences int       `json:"-"`
	ID          int64     `json:"id,omitempty"`
	AssetURN    string    `json:"asset_urn"`
	Consumer    string    `json:"consumer"`
	Source      string    `json:"source"`
	QueryID     string    `json:"query_id,omitempty"`
	SeenAt      time.Time `json:"seen_at"`
}

// GateDecision captures the outcome of evaluating the contract gate for a change.
type GateDecision struct {
	ChangeID    string        `json:"change_id"`
	Pass        bool          `json:"pass"`
	Reasons     []string      `json:"reasons"`
	QuietWindow time.Duration `json:"quiet_window"`
	EvaluatedAt time.Time     `json:"evaluated_at"`
}

// AuditEvent is an append-only record of a state mutation.
type AuditEvent struct {
	ID        int64     `json:"id,omitempty"`
	ChangeID  string    `json:"change_id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Before    string    `json:"before,omitempty"`
	After     string    `json:"after,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}
