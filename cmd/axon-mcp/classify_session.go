package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/llm/claudecli"
	"github.com/tyrohunt/axon/internal/rag"
)

const (
	classifyMaxTok  = 1024
	maxInputChars   = 180_000 // ~45k tokens — abort threshold
	defaultWindowSz = 40
)

func classifySessionToolDef() map[string]any {
	return map[string]any{
		"name": "classify_session",
		"description": "Run Haiku over a ply session's turns to extract typed signals " +
			"(generativity_signal, resolved_decision, frontier_gap, etc.). " +
			"Requires ANTHROPIC_API_KEY. Defaults to the most recent session. " +
			"Use max_turns + turn_offset for windowed classification of long sessions. " +
			"Aborts with windowing instructions if the session exceeds ~45k tokens.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{
					"type":        "string",
					"description": "Session ID to classify (default: most recent session)",
				},
				"max_turns": map[string]any{
					"type":        "number",
					"description": "Max turns to process in this window (default: 40)",
				},
				"turn_offset": map[string]any{
					"type":        "number",
					"description": "Start at this turn index for windowed processing (default: 0)",
				},
				"model": map[string]any{
					"type":        "string",
					"description": "Claude model to use via CLI (default: claude-sonnet-4-6)",
				},
			},
		},
	}
}

type classifySessionArgs struct {
	SessionID  string `json:"session_id,omitempty"`
	MaxTurns   int    `json:"max_turns,omitempty"`
	TurnOffset int    `json:"turn_offset,omitempty"`
	Model      string `json:"model,omitempty"` // default: claude-sonnet-4-6
}

// classifySession runs the claude CLI over a session's ply turns and extracts typed signals.
// Writes results to ply_sessions/.signals/<session_id>.signals.jsonl.
// Aborts with windowing instructions if the session exceeds ~45k tokens.
func classifySession(root string, args classifySessionArgs) (string, error) {
	plyDir := filepath.Join(root, "ply_sessions")
	records, err := rag.LoadPlyRecords(plyDir)
	if err != nil || len(records) == 0 {
		return "no ply records found", nil
	}

	sessionID, sessionRecs, err := resolveSession(records, args.SessionID)
	if err != nil {
		return "", err
	}

	offset := args.TurnOffset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(sessionRecs) {
		return fmt.Sprintf("turn_offset %d exceeds session length %d", offset, len(sessionRecs)), nil
	}
	windowRecs := sessionRecs[offset:]
	maxTurns := args.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultWindowSz
	}
	if maxTurns < len(windowRecs) {
		windowRecs = windowRecs[:maxTurns]
	}

	totalChars := 0
	for _, r := range windowRecs {
		totalChars += len(r.Content)
	}
	if totalChars > maxInputChars {
		return fmt.Sprintf(
			"window is ~%dk tokens (%d chars) — too large for one-shot classification.\n"+
				"Resume with: classify_session(session_id=%q, max_turns=%d, turn_offset=%d)\n"+
				"Then:        classify_session(session_id=%q, max_turns=%d, turn_offset=%d)",
			totalChars/4000, totalChars,
			sessionID, defaultWindowSz, offset,
			sessionID, defaultWindowSz, offset+defaultWindowSz,
		), nil
	}

	model := args.Model
	if model == "" {
		model = "claude-sonnet-4-6"
	}

	client := claudecli.New("")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var sb strings.Builder
	for chunk := range client.Stream(ctx, model, classifySystem(), []llm.Message{
		{Role: "user", Content: buildClassifyPrompt(sessionID, windowRecs)},
	}, classifyMaxTok) {
		if chunk.Error != nil {
			return "", fmt.Errorf("classify: llm: %w", chunk.Error)
		}
		sb.WriteString(chunk.Text)
	}
	raw := strings.TrimSpace(sb.String())

	var signals []Signal
	if err := json.Unmarshal([]byte(raw), &signals); err != nil {
		return fmt.Sprintf("classify: parse error: %v\nraw output:\n%s", err, raw), nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for i := range signals {
		signals[i].SessionID = sessionID
		signals[i].Status = "pending"
		signals[i].CapturedAt = now
		if signals[i].ID == "" {
			signals[i].ID = signalID(signals[i].Type, signals[i].Summary)
		}
		if signals[i].Priority == "" {
			signals[i].Priority = "medium"
		}
	}

	outPath := filepath.Join(plyDir, ".signals", sessionID+".signals.jsonl")
	for _, sig := range signals {
		if err := writeSignal(outPath, sig); err != nil {
			return "", fmt.Errorf("classify: write: %w", err)
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "classified %d signals from session %s (turns %d–%d, ~%dk chars)\n",
		len(signals), sessionID, offset, offset+len(windowRecs)-1, totalChars/1000)
	if offset+len(windowRecs) < len(sessionRecs) {
		fmt.Fprintf(&out, "more turns remain — next: classify_session(session_id=%q, max_turns=%d, turn_offset=%d)\n",
			sessionID, maxTurns, offset+len(windowRecs))
	}
	out.WriteString("\n")
	for _, s := range signals {
		fmt.Fprintf(&out, "[%s] %s — %s\n  %s\n", strings.ToUpper(s.Priority), s.Type, s.ID, s.Summary)
		if s.GapReason != "" {
			fmt.Fprintf(&out, "  gap_reason: %s\n", s.GapReason)
		}
	}
	fmt.Fprintf(&out, "\nwritten to: %s", outPath)
	return out.String(), nil
}

func resolveSession(records []rag.PlyRecord, sessionID string) (string, []rag.PlyRecord, error) {
	bySession := map[string][]rag.PlyRecord{}
	for _, r := range records {
		bySession[r.SessionID] = append(bySession[r.SessionID], r)
	}

	if sessionID != "" {
		recs, ok := bySession[sessionID]
		if !ok {
			return "", nil, fmt.Errorf("session %q not found in ply records", sessionID)
		}
		return sessionID, recs, nil
	}

	type kv struct {
		id  string
		ts  string
		rec []rag.PlyRecord
	}
	var sessions []kv
	for id, recs := range bySession {
		latest := ""
		for _, r := range recs {
			if r.Timestamp > latest {
				latest = r.Timestamp
			}
		}
		sessions = append(sessions, kv{id, latest, recs})
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ts > sessions[j].ts })
	s := sessions[0]
	return s.id, s.rec, nil
}

func buildClassifyPrompt(sessionID string, records []rag.PlyRecord) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Session: %s\nTurns: %d\n\n", sessionID, len(records))
	sb.WriteString("Conversation:\n")
	for i, r := range records {
		fmt.Fprintf(&sb, "\n[%d] %s:\n%s\n", i, r.Role, r.Content)
	}
	sb.WriteString(`

Extract signals from the assistant turns above. Focus on:
- Assistant turns where frontier thinking is articulated ("the right approach", "what we don't have yet", "the frontier here")
- Moments where a design decision was made or closed
- Ideas raised but not resolved
- Concepts repeated across multiple turns (strong signal of importance)
- Specific TODOs stated with enough detail to act on

Output ONLY a JSON array. Each object must have:
{
  "type": "generativity_signal|resolved_decision|open_decision|frontier_gap|prioritized_todo|repetition",
  "summary": "one sentence",
  "detail": "2-3 sentences with context",
  "source_turns": [0, 1],
  "gap_reason": "not_implemented|not_decided|doc_lag|frontier_undefined|null",
  "frontier_definition": "what good looks like, if articulable",
  "frontier_source": "inferred_from_ply|none",
  "priority": "high|medium|low"
}

Return [] if no clear signals. Output only the JSON array — no prose.`)
	return sb.String()
}

func classifySystem() string {
	return "You are a signal extractor for a learning system's session history. " +
		"Extract only signals with clear evidence in the conversation. " +
		"Be conservative — prefer fewer high-quality signals over many weak ones. " +
		"Output only valid JSON."
}
