package queue

import (
	"context"
	"encoding/json"
	"time"
)

// EntryStatus is the lifecycle state of a PipelineEntry.
type EntryStatus string

const (
	StatusPending    EntryStatus = "pending"
	StatusInProgress EntryStatus = "in_progress"
	StatusCompleted  EntryStatus = "completed"
	StatusFailed     EntryStatus = "failed"
	StatusDeadLetter EntryStatus = "dead_letter"
)

// PipelineEntry is the persisted form of a queue item.
// WorkItem is the in-memory channel form — see central.go.
type PipelineEntry struct {
	ID             string          `json:"id"`
	IdempotencyKey string          `json:"idempotency_key"`
	UserID         string          `json:"user_id"`
	BranchName     string          `json:"branch_name"`
	Operation      Operation       `json:"operation"`
	Payload        json.RawMessage `json:"payload"`
	AffectsFiles   []string        `json:"affects_files,omitempty"`
	Priority       int             `json:"priority"`
	Status         EntryStatus     `json:"status"`
	Attempts       int             `json:"attempts"`
	MaxAttempts    int             `json:"max_attempts"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	NextRetryAt    *time.Time      `json:"next_retry_at,omitempty"`
	CompletedAt    *time.Time      `json:"completed_at,omitempty"`
	CommitHash     string          `json:"commit_hash,omitempty"`
	LastError      string          `json:"last_error,omitempty"`
}

// PipelineStore persists queue entries across process restarts.
// Implementations: JSONLStore (offline-safe default), MongoDB (future).
type PipelineStore interface {
	// Enqueue persists a new entry. No-op (returns nil) if IdempotencyKey already exists.
	Enqueue(ctx context.Context, entry PipelineEntry) error

	// FindByID returns the entry with the given ID.
	FindByID(ctx context.Context, id string) (PipelineEntry, error)

	// FindByIdempotencyKey returns the entry and true if found.
	FindByIdempotencyKey(ctx context.Context, key string) (PipelineEntry, bool, error)

	// MarkInProgress transitions the entry to in_progress.
	MarkInProgress(ctx context.Context, id string) error

	// MarkCompleted transitions the entry to completed and records the git commit hash
	// (empty string in MongoDB mode or when no files were committed).
	MarkCompleted(ctx context.Context, id string, commitHash string) error

	// MarkFailed records the error, updated attempt count, and next retry time.
	MarkFailed(ctx context.Context, id string, attempts int, errMsg string, nextRetry *time.Time) error

	// MarkDeadLetter moves the entry to dead_letter after MaxAttempts exhausted.
	MarkDeadLetter(ctx context.Context, id string, attempts int, lastErr string) error

	// ListByStatus returns entries matching status, ordered by CreatedAt asc.
	ListByStatus(ctx context.Context, status EntryStatus) ([]PipelineEntry, error)

	// ListByFilter returns entries matching all non-zero filter fields, ordered by CreatedAt asc.
	ListByFilter(ctx context.Context, f EntryFilter) ([]PipelineEntry, error)

	// Stats returns aggregate counts for the monitoring endpoint.
	Stats(ctx context.Context) (QueueStats, error)

	// ListStaleInProgress returns in_progress entries whose UpdatedAt is before cutoff.
	// Used for stall detection: worker crashed mid-execution.
	ListStaleInProgress(ctx context.Context, before time.Time) ([]PipelineEntry, error)
}

// EntryFilter narrows ListByFilter results. Zero-value fields are ignored (match all).
type EntryFilter struct {
	Status    EntryStatus
	UserID    string
	Operation Operation
}

// QueueStats is the response shape for GET /api/queue/stats.
type QueueStats struct {
	ByStatus    map[EntryStatus]int                     `json:"by_status"`
	ByUser      map[string]map[EntryStatus]int          `json:"by_user"`
	ByOperation map[Operation]map[EntryStatus]int       `json:"by_operation"`
	Active      []PipelineEntry                         `json:"active"` // in_progress entries
}
