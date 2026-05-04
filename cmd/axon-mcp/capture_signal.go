package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func captureSignalToolDef() map[string]any {
	return map[string]any{
		"name": "capture_signal",
		"description": "Manually push a generativity signal to the pending queue. " +
			"Use this mid-session when you notice an important idea, decision, or frontier gap " +
			"that you don't want to lose. Faster than waiting for the classifier. " +
			"Writes to ply_sessions/.signals/pending.jsonl.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type": map[string]any{
					"type":        "string",
					"description": "Signal type: generativity_signal | resolved_decision | open_decision | frontier_gap | prioritized_todo | repetition",
				},
				"summary": map[string]any{
					"type":        "string",
					"description": "One sentence summary of the signal",
				},
				"detail": map[string]any{
					"type":        "string",
					"description": "2-3 sentences of context (optional)",
				},
				"session_id": map[string]any{
					"type":        "string",
					"description": "Session this signal came from (optional)",
				},
				"priority": map[string]any{
					"type":        "string",
					"description": "high | medium | low (default: medium)",
				},
			},
			"required": []string{"type", "summary"},
		},
	}
}

// Signal is one classified generativity signal written to .signals/.
type Signal struct {
	ID             string `json:"id"`
	Type           string `json:"type"`            // generativity_signal|resolved_decision|open_decision|frontier_gap|prioritized_todo|repetition
	Summary        string `json:"summary"`         // one sentence
	Detail         string `json:"detail,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	RelatedSection string `json:"related_doc_section,omitempty"`
	GapReason      string `json:"gap_reason,omitempty"`      // not_implemented|not_decided|doc_lag|frontier_undefined
	FrontierDef    string `json:"frontier_definition,omitempty"`
	FrontierSource string `json:"frontier_source,omitempty"` // inferred_from_ply|explicit_frontier_doc|none
	Priority       string `json:"priority"`                  // high|medium|low
	Status         string `json:"status"`                    // pending|approved|dismissed
	CapturedAt     string `json:"captured_at"`
}

type captureSignalArgs struct {
	Type      string `json:"type"`
	Summary   string `json:"summary"`
	Detail    string `json:"detail,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Priority  string `json:"priority,omitempty"`
}

// captureSignal writes a manually captured signal directly to the pending queue.
// This is the escape hatch for in-session signals the classifier might miss.
func captureSignal(root string, args captureSignalArgs) (string, error) {
	if args.Type == "" || args.Summary == "" {
		return "", fmt.Errorf("type and summary are required")
	}
	validTypes := map[string]bool{
		"generativity_signal": true, "resolved_decision": true,
		"open_decision": true, "frontier_gap": true,
		"prioritized_todo": true, "repetition": true,
	}
	if !validTypes[args.Type] {
		return "", fmt.Errorf("invalid type %q — must be one of: generativity_signal, resolved_decision, open_decision, frontier_gap, prioritized_todo, repetition", args.Type)
	}
	if args.Priority == "" {
		args.Priority = "medium"
	}

	sig := Signal{
		ID:         signalID(args.Type, args.Summary),
		Type:       args.Type,
		Summary:    args.Summary,
		Detail:     args.Detail,
		SessionID:  args.SessionID,
		Priority:   args.Priority,
		Status:     "pending",
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
	}

	pendingPath := filepath.Join(root, "ply_sessions", ".signals", "pending.jsonl")
	if err := writeSignal(pendingPath, sig); err != nil {
		return "", fmt.Errorf("write signal: %w", err)
	}

	return fmt.Sprintf("captured signal %s\ntype: %s\nsummary: %s\npriority: %s\nwritten to: %s",
		sig.ID, sig.Type, sig.Summary, sig.Priority, pendingPath), nil
}

func signalID(typ, summary string) string {
	key := typ + "|" + summary
	if len(key) > 80 {
		key = key[:80]
	}
	h := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%x", h[:6])
}

func writeSignal(path string, sig Signal) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(sig)
}
