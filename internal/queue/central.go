// Package queue implements the central queue goroutine — the Go equivalent of a JS
// event loop. A single goroutine reads from a buffered channel; every mutation in
// v2.5+ goes through this queue before touching any file, git repo, or LLM call.
//
// Durability contract: Enqueue() persists to the JSONL store FIRST, then pushes to
// the in-memory channel. If the process crashes between those two steps, drainStore()
// on the next startup re-enqueues all PENDING entries from the file. No item is lost.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
)

var backoffSchedule = []time.Duration{
	10 * time.Second,
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
}

const (
	channelBuffer      = 1000
	pollInterval       = 5 * time.Second
	stallThreshold     = 5 * time.Minute
	defaultMaxAttempts = 5
)

// WorkItem is the in-memory representation flowing through the channel.
// Payload is JSON-encoded so handlers can unmarshal into their own types.
type WorkItem struct {
	ID             string
	IdempotencyKey string
	UserID         string
	BranchName     string
	Operation      Operation
	Payload        json.RawMessage
	AffectsFiles   []string // paths to git add after handler succeeds (relative to repo root)
	Priority       int
	CreatedAt      time.Time
	Attempts       int
	MaxAttempts    int
	NextRetryAt    *time.Time
}

// EnqueueRequest is the caller-facing input. Payload is any JSON-serializable value.
type EnqueueRequest struct {
	IdempotencyKey string
	UserID         string
	BranchName     string
	Operation      Operation
	Payload        any
	AffectsFiles   []string // paths to commit after this operation succeeds
	Priority       int      // -1 = high, 0 = normal, 1 = low
}

// EnqueueResult is returned from a successful Enqueue call.
type EnqueueResult struct {
	ID     string
	Status EntryStatus
}

// CentralQueue is the single-goroutine event loop for all v2.5+ mutations.
// Register handlers before calling Run. Call Run in exactly ONE goroutine.
type CentralQueue struct {
	ch       chan WorkItem
	store    PipelineStore
	git      *GitCommitter     // nil = git commit step skipped (tests, MongoDB mode)
	worktrees *WorktreeRegistry // nil = single-user/dev mode (no worktree isolation)
	handlers map[Operation]OpHandler
}

// NewCentralQueue creates a queue backed by store. Pass a GitCommitter to enable
// the git-commit-as-atomic-boundary step after each successful handler execution.
// Pass a WorktreeRegistry to enable per-user branch isolation (F7.5); nil skips
// worktree operations and uses the main repo for all commits (dev mode).
func NewCentralQueue(store PipelineStore, git *GitCommitter, worktrees *WorktreeRegistry) *CentralQueue {
	return &CentralQueue{
		ch:        make(chan WorkItem, channelBuffer),
		store:     store,
		git:       git,
		worktrees: worktrees,
		handlers:  make(map[Operation]OpHandler),
	}
}

// Register wires an OpHandler for the given operation.
// Must be called before Run.
func (q *CentralQueue) Register(op Operation, h OpHandler) {
	q.handlers[op] = h
}

// Enqueue persists the item durably first, then pushes to the in-memory channel.
// If IdempotencyKey already exists, returns the existing entry without re-enqueuing.
// Safe to call from any goroutine concurrently.
func (q *CentralQueue) Enqueue(ctx context.Context, req EnqueueRequest) (EnqueueResult, error) {
	existing, found, err := q.store.FindByIdempotencyKey(ctx, req.IdempotencyKey)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("enqueue: idempotency check: %w", err)
	}
	if found {
		return EnqueueResult{ID: existing.ID, Status: existing.Status}, nil
	}

	// Enforce tenant limit before persisting — eagerly provision the worktree
	// so the 503 fires at enqueue time, not at execution time.
	if q.worktrees != nil && req.UserID != "" {
		if _, err := q.worktrees.Get(ctx, req.UserID); err != nil {
			return EnqueueResult{}, fmt.Errorf("enqueue: %w", err)
		}
	}

	payload, err := json.Marshal(req.Payload)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("enqueue: marshal payload: %w", err)
	}

	entry := PipelineEntry{
		ID:             uuid.New().String(),
		IdempotencyKey: req.IdempotencyKey,
		UserID:         req.UserID,
		BranchName:     req.BranchName,
		Operation:      req.Operation,
		Payload:        payload,
		AffectsFiles:   req.AffectsFiles,
		Priority:       req.Priority,
		Status:         StatusPending,
		Attempts:       0,
		MaxAttempts:    defaultMaxAttempts,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	// Durable first — if the channel push is lost, drainStore recovers on restart.
	if err := q.store.Enqueue(ctx, entry); err != nil {
		return EnqueueResult{}, fmt.Errorf("enqueue: persist: %w", err)
	}

	select {
	case q.ch <- entryToWorkItem(entry):
	default: // channel full: store is the backup, pollStore will pick it up
	}

	return EnqueueResult{ID: entry.ID, Status: StatusPending}, nil
}

// Run is the event loop. ONE goroutine. Never call concurrently.
// Blocks until ctx is cancelled.
func (q *CentralQueue) Run(ctx context.Context) {
	if q.worktrees != nil {
		if err := q.worktrees.Recover(); err != nil {
			log.Printf("queue: worktree recover on startup: %v", err)
		}
	}
	q.drainStore(ctx)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case item := <-q.ch:
			q.process(ctx, item) // blocking: item N+1 waits until item N completes
		case <-ticker.C:
			q.pollStore(ctx)
		}
	}
}

// process executes one WorkItem. This is the atomic boundary — it runs to completion
// before the next item is dequeued.
func (q *CentralQueue) process(ctx context.Context, item WorkItem) {
	// Re-read from store to get authoritative status. Guards against duplicate channel
	// pushes (e.g. pollStore + drainStore both enqueued the same item).
	entry, err := q.store.FindByID(ctx, item.ID)
	if err != nil {
		log.Printf("queue: process: find %s: %v", item.ID, err)
		return
	}
	switch entry.Status {
	case StatusCompleted, StatusDeadLetter, StatusInProgress:
		return // already handled or being handled
	}
	if entry.NextRetryAt != nil && time.Now().Before(*entry.NextRetryAt) {
		return // not ready; pollStore will re-enqueue when the backoff window passes
	}

	if err := q.store.MarkInProgress(ctx, item.ID); err != nil {
		log.Printf("queue: mark in_progress %s: %v", item.ID, err)
		return
	}

	// Resolve the user's worktree path. Empty in dev mode (nil registry or no UserID).
	var worktreePath string
	if q.worktrees != nil && item.UserID != "" {
		wt, wtErr := q.worktrees.Get(ctx, item.UserID)
		if wtErr != nil {
			log.Printf("queue: resolve worktree for user %q: %v", item.UserID, wtErr)
			_ = q.store.MarkFailed(ctx, item.ID, entry.Attempts, fmt.Sprintf("worktree: %v", wtErr), nil)
			return
		}
		worktreePath = wt.Path
	}

	h, ok := q.handlers[item.Operation]
	if !ok {
		log.Printf("queue: no handler for %q — dead lettering %s", item.Operation, item.ID)
		_ = q.store.MarkDeadLetter(ctx, item.ID, entry.Attempts, "no handler registered")
		return
	}

	// item.Attempts reflects the store value at enqueue time; increment for this execution.
	item.Attempts = entry.Attempts + 1
	execErr := h.Handle(ctx, item)

	if execErr == nil {
		commitHash, gitErr := q.commitIfNeeded(item, worktreePath)
		if gitErr != nil {
			// git commit failed — retry the whole item so files reach a committed state.
			log.Printf("queue: git commit failed for %s: %v", item.ID, gitErr)
			nextRetry := time.Now().Add(backoffFor(item.Attempts))
			_ = q.store.MarkFailed(ctx, item.ID, item.Attempts, fmt.Sprintf("git commit: %v", gitErr), &nextRetry)
			return
		}
		if err := q.store.MarkCompleted(ctx, item.ID, commitHash); err != nil {
			log.Printf("queue: mark completed %s: %v", item.ID, err)
		}
		return
	}

	log.Printf("queue: %q failed (attempt %d/%d): %v", item.Operation, item.Attempts, item.MaxAttempts, execErr)

	if item.Attempts >= item.MaxAttempts {
		_ = q.store.MarkDeadLetter(ctx, item.ID, item.Attempts, execErr.Error())
		log.Printf("queue: dead letter %s after %d attempts", item.ID, item.Attempts)
		return
	}

	nextRetry := time.Now().Add(backoffFor(item.Attempts))
	_ = q.store.MarkFailed(ctx, item.ID, item.Attempts, execErr.Error(), &nextRetry)
}

// drainStore re-enqueues PENDING and stale IN_PROGRESS entries on startup.
// This is crash recovery — no item is lost across process restarts.
func (q *CentralQueue) drainStore(ctx context.Context) {
	pending, err := q.store.ListByStatus(ctx, StatusPending)
	if err != nil {
		log.Printf("queue: drain pending: %v", err)
	}
	for _, e := range pending {
		select {
		case q.ch <- entryToWorkItem(e):
		default:
		}
	}

	stale, err := q.store.ListStaleInProgress(ctx, time.Now().Add(-stallThreshold))
	if err != nil {
		log.Printf("queue: drain stale in_progress: %v", err)
	}
	for _, e := range stale {
		log.Printf("queue: stale in_progress on startup — resetting %s (op=%s)", e.ID, e.Operation)
		_ = q.store.MarkFailed(ctx, e.ID, e.Attempts, "stale in_progress on startup", nil)
		select {
		case q.ch <- entryToWorkItem(e):
		default:
		}
	}
}

// pollStore picks up items that missed the channel and detects mid-run stalls.
// Called every pollInterval by the event loop ticker.
func (q *CentralQueue) pollStore(ctx context.Context) {
	// Re-enqueue pending items that missed the channel (channel was full at enqueue time).
	pending, err := q.store.ListByStatus(ctx, StatusPending)
	if err != nil {
		log.Printf("queue: poll pending: %v", err)
	}
	for _, e := range pending {
		select {
		case q.ch <- entryToWorkItem(e):
		default:
		}
	}

	// Detect stalled in_progress entries (worker was killed mid-execution).
	stale, err := q.store.ListStaleInProgress(ctx, time.Now().Add(-stallThreshold))
	if err != nil {
		log.Printf("queue: poll stale: %v", err)
	}
	for _, e := range stale {
		log.Printf("queue: stall detected %s (op=%s, last_updated=%s)", e.ID, e.Operation, e.UpdatedAt.Format(time.RFC3339))
		_ = q.store.MarkFailed(ctx, e.ID, e.Attempts, "stall detected by poll", nil)
		select {
		case q.ch <- entryToWorkItem(e):
		default:
		}
	}

	// Re-enqueue failed entries whose retry window has passed.
	failed, err := q.store.ListByStatus(ctx, StatusFailed)
	if err != nil {
		log.Printf("queue: poll failed: %v", err)
	}
	now := time.Now()
	for _, e := range failed {
		if e.NextRetryAt == nil || now.After(*e.NextRetryAt) {
			select {
			case q.ch <- entryToWorkItem(e):
			default:
			}
		}
	}
}

// commitIfNeeded runs a git commit when a GitCommitter is configured and the item
// declares affected files. worktreePath non-empty means commit inside a user's
// worktree (multi-tenant mode); empty falls back to the main repo (dev mode).
// Returns the commit hash (empty if skipped or nothing to commit).
func (q *CentralQueue) commitIfNeeded(item WorkItem, worktreePath string) (string, error) {
	if q.git == nil || len(item.AffectsFiles) == 0 {
		return "", nil
	}
	msg := CommitMessage(item.Operation, item.ID)
	if worktreePath != "" {
		return q.git.CommitAt(worktreePath, item.AffectsFiles, msg)
	}
	return q.git.Commit(item.AffectsFiles, msg)
}

func backoffFor(attempt int) time.Duration {
	idx := attempt - 1
	if idx < 0 {
		return backoffSchedule[0]
	}
	if idx >= len(backoffSchedule) {
		return backoffSchedule[len(backoffSchedule)-1]
	}
	return backoffSchedule[idx]
}

func entryToWorkItem(e PipelineEntry) WorkItem {
	return WorkItem{
		ID:             e.ID,
		IdempotencyKey: e.IdempotencyKey,
		UserID:         e.UserID,
		BranchName:     e.BranchName,
		Operation:      e.Operation,
		Payload:        e.Payload,
		AffectsFiles:   e.AffectsFiles,
		Priority:       e.Priority,
		CreatedAt:      e.CreatedAt,
		Attempts:       e.Attempts,
		MaxAttempts:    e.MaxAttempts,
		NextRetryAt:    e.NextRetryAt,
	}
}
