package rag

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HitRecord is one line in ply_sessions/.hits.jsonl — one entry per returned hit per search.
type HitRecord struct {
	Ts        string `json:"ts"`
	SessionID string `json:"session_id"`
	Line      int    `json:"line"`
	Query     string `json:"query"`
}

// HitSummary aggregates hit counts for a single (session_id, line) pair.
type HitSummary struct {
	SessionID string `json:"session_id"`
	Line      int    `json:"line"`
	HitCount  int    `json:"hit_count"`
	Date      string `json:"date,omitempty"`
	Role      string `json:"role,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
}

var hitsMu sync.Mutex

// NewHitLogger returns a HitSink that appends one HitRecord per returned hit to hitsPath.
// Thread-safe. Errors are silently discarded — hit logging is best-effort telemetry.
func NewHitLogger(hitsPath string) func([]Hit, string) {
	return func(hits []Hit, query string) {
		if len(hits) == 0 {
			return
		}
		hitsMu.Lock()
		defer hitsMu.Unlock()
		f, err := os.OpenFile(hitsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			return
		}
		defer f.Close()
		ts := time.Now().UTC().Format(time.RFC3339)
		enc := json.NewEncoder(f)
		for _, h := range hits {
			line, _ := strconv.Atoi(h.Meta["line"])
			_ = enc.Encode(HitRecord{
				Ts:        ts,
				SessionID: h.Meta["session_id"],
				Line:      line,
				Query:     query,
			})
		}
	}
}

// LoadHitSummaries reads hitsPath, counts occurrences per (session_id, line), and enriches
// each summary with content from records (looked up by session_id + line).
// Returns nil, nil when hitsPath does not exist.
func LoadHitSummaries(hitsPath string, records []PlyRecord) ([]HitSummary, error) {
	data, err := os.ReadFile(hitsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	type key struct {
		sessionID string
		line      int
	}
	counts := map[key]int{}
	for _, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var rec HitRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.SessionID == "" {
			continue
		}
		counts[key{rec.SessionID, rec.Line}]++
	}

	// Build lookup from records for snippet enrichment
	type recKey struct {
		sessionID string
		line      int
	}
	lookup := make(map[recKey]PlyRecord, len(records))
	for _, r := range records {
		lookup[recKey{r.SessionID, r.LineNum}] = r
	}

	summaries := make([]HitSummary, 0, len(counts))
	for k, c := range counts {
		s := HitSummary{SessionID: k.sessionID, Line: k.line, HitCount: c}
		if r, ok := lookup[recKey{k.sessionID, k.line}]; ok {
			s.Date = r.Date
			s.Role = r.Role
			snippet := r.Content
			if len(snippet) > 200 {
				snippet = snippet[:200] + "…"
			}
			s.Snippet = snippet
		}
		summaries = append(summaries, s)
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].HitCount > summaries[j].HitCount
	})
	return summaries, nil
}
