package queue

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const queueFilename = "_pipeline_queue.jsonl"

// JSONLStore is the offline-safe PipelineStore implementation.
// All entries are stored as newline-delimited JSON in a single file.
// Writes are atomic (write-to-temp + rename). Protected by a mutex for
// concurrent HTTP enqueue calls vs. the single worker goroutine.
type JSONLStore struct {
	path string
	mu   sync.Mutex
}

func NewJSONLStore(dir string) *JSONLStore {
	return &JSONLStore{path: filepath.Join(dir, queueFilename)}
}

func (s *JSONLStore) Enqueue(_ context.Context, entry PipelineEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IdempotencyKey == entry.IdempotencyKey {
			return nil
		}
	}
	return s.writeAll(append(entries, entry))
}

func (s *JSONLStore) FindByID(_ context.Context, id string) (PipelineEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return PipelineEntry{}, err
	}
	for _, e := range entries {
		if e.ID == id {
			return e, nil
		}
	}
	return PipelineEntry{}, fmt.Errorf("queue: entry %s not found", id)
}

func (s *JSONLStore) FindByIdempotencyKey(_ context.Context, key string) (PipelineEntry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return PipelineEntry{}, false, err
	}
	for _, e := range entries {
		if e.IdempotencyKey == key {
			return e, true, nil
		}
	}
	return PipelineEntry{}, false, nil
}

func (s *JSONLStore) MarkInProgress(_ context.Context, id string) error {
	return s.update(id, func(e *PipelineEntry) {
		e.Status = StatusInProgress
		e.UpdatedAt = time.Now()
	})
}

func (s *JSONLStore) MarkCompleted(_ context.Context, id string, commitHash string) error {
	return s.update(id, func(e *PipelineEntry) {
		now := time.Now()
		e.Status = StatusCompleted
		e.UpdatedAt = now
		e.CompletedAt = &now
		e.CommitHash = commitHash
		e.LastError = ""
	})
}

func (s *JSONLStore) MarkFailed(_ context.Context, id string, attempts int, errMsg string, nextRetry *time.Time) error {
	return s.update(id, func(e *PipelineEntry) {
		e.Status = StatusFailed
		e.Attempts = attempts
		e.LastError = errMsg
		e.NextRetryAt = nextRetry
		e.UpdatedAt = time.Now()
	})
}

func (s *JSONLStore) MarkDeadLetter(_ context.Context, id string, attempts int, lastErr string) error {
	return s.update(id, func(e *PipelineEntry) {
		e.Status = StatusDeadLetter
		e.Attempts = attempts
		e.LastError = lastErr
		e.UpdatedAt = time.Now()
	})
}

func (s *JSONLStore) ListByStatus(_ context.Context, status EntryStatus) ([]PipelineEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	var result []PipelineEntry
	for _, e := range entries {
		if e.Status == status {
			result = append(result, e)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result, nil
}

func (s *JSONLStore) ListByFilter(_ context.Context, f EntryFilter) ([]PipelineEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	var result []PipelineEntry
	for _, e := range entries {
		if f.Status != "" && e.Status != f.Status {
			continue
		}
		if f.UserID != "" && e.UserID != f.UserID {
			continue
		}
		if f.Operation != "" && e.Operation != f.Operation {
			continue
		}
		result = append(result, e)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result, nil
}

func (s *JSONLStore) Stats(_ context.Context) (QueueStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return QueueStats{}, err
	}
	stats := QueueStats{
		ByStatus:    make(map[EntryStatus]int),
		ByUser:      make(map[string]map[EntryStatus]int),
		ByOperation: make(map[Operation]map[EntryStatus]int),
	}
	for _, e := range entries {
		stats.ByStatus[e.Status]++
		if e.UserID != "" {
			if stats.ByUser[e.UserID] == nil {
				stats.ByUser[e.UserID] = make(map[EntryStatus]int)
			}
			stats.ByUser[e.UserID][e.Status]++
		}
		if stats.ByOperation[e.Operation] == nil {
			stats.ByOperation[e.Operation] = make(map[EntryStatus]int)
		}
		stats.ByOperation[e.Operation][e.Status]++
		if e.Status == StatusInProgress {
			stats.Active = append(stats.Active, e)
		}
	}
	return stats, nil
}

func (s *JSONLStore) ListStaleInProgress(_ context.Context, before time.Time) ([]PipelineEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return nil, err
	}
	var result []PipelineEntry
	for _, e := range entries {
		if e.Status == StatusInProgress && e.UpdatedAt.Before(before) {
			result = append(result, e)
		}
	}
	return result, nil
}

func (s *JSONLStore) update(id string, fn func(*PipelineEntry)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadAll()
	if err != nil {
		return err
	}
	found := false
	for i := range entries {
		if entries[i].ID == id {
			fn(&entries[i])
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("queue: entry %s not found", id)
	}
	return s.writeAll(entries)
}

func (s *JSONLStore) loadAll() ([]PipelineEntry, error) {
	f, err := os.Open(s.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("queue: open %s: %w", s.path, err)
	}
	defer f.Close()

	var entries []PipelineEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e PipelineEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("queue: corrupt line in %s: %w", s.path, err)
		}
		entries = append(entries, e)
	}
	return entries, sc.Err()
}

// writeAll writes all entries atomically via temp file + rename.
func (s *JSONLStore) writeAll(entries []PipelineEntry) error {
	tmp := s.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("queue: create tmp file: %w", err)
	}
	w := bufio.NewWriter(f)
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return fmt.Errorf("queue: marshal entry %s: %w", e.ID, err)
		}
		w.Write(b)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("queue: flush: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("queue: close tmp: %w", err)
	}
	return os.Rename(tmp, s.path)
}
