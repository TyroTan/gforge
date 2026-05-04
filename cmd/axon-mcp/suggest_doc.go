package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tyrohunt/axon/internal/rag"
)

func suggestDocToolDef() map[string]any {
	return map[string]any{
		"name": "suggest_doc_update",
		"description": "Compare what ply_sessions say about a topic against what the target doc currently says. " +
			"Returns: ply hits (assistant turns), doc section hits, and a divergence signal. " +
			"Read-only — never writes. Use to find stale doc sections or new section candidates. " +
			"To then update the doc: POST /queue operation=summarize. To capture a signal: capture_signal.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"description": "Topic or keyword to compare across ply history and doc",
				},
				"target_file": map[string]any{
					"type":        "string",
					"description": "Doc file to compare against (default: DESIGN.md)",
				},
			},
			"required": []string{"topic"},
		},
	}
}

type suggestDocArgs struct {
	Topic      string `json:"topic"`
	TargetFile string `json:"target_file"`
}

// suggestDoc compares what ply_sessions say about a topic against what the
// target doc currently says. Read-only — never writes. Returns a structured
// comparison: ply hits, doc hits, and a divergence signal.
func suggestDoc(root string, args suggestDocArgs) (string, error) {
	if args.TargetFile == "" {
		args.TargetFile = "DESIGN.md"
	}

	plyDir := filepath.Join(root, "ply_sessions")
	records, err := rag.LoadPlyRecords(plyDir)
	if err != nil || len(records) == 0 {
		return "no ply records found — capture some sessions first", nil
	}

	// Prefer assistant turns (frontier articulation lives there)
	var assistantRecs []rag.PlyRecord
	for _, r := range records {
		if r.Role == "assistant" {
			assistantRecs = append(assistantRecs, r)
		}
	}
	if len(assistantRecs) == 0 {
		assistantRecs = records // fall back to all roles
	}

	plyIdx := rag.BuildBM25Index(assistantRecs)
	plyResult := plyIdx.Search(args.Topic, rag.SearchOpts{K: 6, ExactBoost: 1.5, MinMatchFrac: 0.2})

	// Search target doc for matching section
	chunks, err := rag.LoadMDChunksByFiles(root, []string{args.TargetFile}, 800)
	if err != nil {
		return fmt.Sprintf("could not load %s: %v", args.TargetFile, err), nil
	}

	var sb strings.Builder

	// ── ply side ──────────────────────────────────────────────────────────────
	if len(plyResult.Hits) == 0 {
		fmt.Fprintf(&sb, "ply (%d assistant turns searched): no matches for %q\n\n", len(assistantRecs), args.Topic)
	} else {
		fmt.Fprintf(&sb, "ply — %d matches for %q (%d assistant turns):\n", len(plyResult.Hits), args.Topic, len(assistantRecs))
		if len(plyResult.Corrections) > 0 {
			fmt.Fprintf(&sb, "  corrected: %s\n", strings.Join(plyResult.Corrections, ", "))
		}
		for _, h := range plyResult.Hits {
			role := h.Meta["role"]
			fmt.Fprintf(&sb, "\n  [%.2f] %s | %s\n  %s\n", h.Score, h.Source, role, truncate(h.Content, 350))
		}
		sb.WriteString("\n")
	}

	// ── doc side ──────────────────────────────────────────────────────────────
	if len(chunks) == 0 {
		fmt.Fprintf(&sb, "doc (%s): file not found or empty\n\n", args.TargetFile)
	} else {
		docIdx := rag.BuildChunkIndex(chunks)
		docResult := docIdx.Search(args.Topic, rag.SearchOpts{K: 3, ExactBoost: 1.5, MinMatchFrac: 0.3})
		if len(docResult.Hits) == 0 {
			fmt.Fprintf(&sb, "doc (%s): no matching section for %q\n\n", args.TargetFile, args.Topic)
		} else {
			fmt.Fprintf(&sb, "doc (%s) — %d matching sections:\n", args.TargetFile, len(docResult.Hits))
			for _, h := range docResult.Hits {
				fmt.Fprintf(&sb, "\n  [%.2f] %s\n  %s\n", h.Score, h.Source, truncate(h.Content, 400))
			}
			sb.WriteString("\n")
		}

		// ── divergence signal ─────────────────────────────────────────────────
		hasDoc := len(docResult.Hits) > 0
		hasPly := len(plyResult.Hits) > 0

		switch {
		case hasPly && !hasDoc:
			fmt.Fprintf(&sb, "divergence: topic in ply but no doc section — new section candidate\n")
			fmt.Fprintf(&sb, "next: POST /queue operation=summarize query=%q target_file=%s\n", args.Topic, args.TargetFile)
		case hasPly && hasDoc:
			plyTop := plyResult.Hits[0].Score
			docTop := docResult.Hits[0].Score
			if plyTop > docTop*1.4 {
				fmt.Fprintf(&sb, "divergence: ply coverage exceeds doc — doc section may be stale\n")
				fmt.Fprintf(&sb, "next: POST /queue operation=summarize query=%q target_section=%q\n",
					args.Topic, docResult.Hits[0].Source)
			} else {
				fmt.Fprintf(&sb, "divergence: ply and doc coverage appear similar — likely in sync\n")
			}
		case !hasPly && hasDoc:
			fmt.Fprintf(&sb, "divergence: topic in doc but no ply history — no ideation captured yet\n")
		default:
			fmt.Fprintf(&sb, "divergence: no coverage in ply or doc for %q\n", args.Topic)
		}
	}

	fmt.Fprintf(&sb, "\nto manually capture a signal: capture_signal(type=frontier_gap, summary=...)\n")
	return sb.String(), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
