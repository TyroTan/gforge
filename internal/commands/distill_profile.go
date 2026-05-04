package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/rag"
)

const (
	profileModel     = "claude-haiku-4-5-20251001" // batch synthesis uses Haiku — cheap, fast, adequate for list→claim
	profileReduceModel = "claude-sonnet-4-6"        // final reduce uses Sonnet — voice fidelity matters
	profileMaxTokens = 2048
	profileBatchSize = 20
)

// DistillProfileCommand configures a profile distillation run.
type DistillProfileCommand struct {
	PlyDir      string // path to ply_sessions/
	OutputDir   string // path to write profile_signals.md and profile.md
	TopK        int    // signals to extract (default 60)
	MinSessions int    // min sessions threshold (default 2)
	BatchSize   int    // signals per LLM batch (default 20)
}

// DistillProfileResult summarizes what was written.
type DistillProfileResult struct {
	SignalsExtracted  int    `json:"signals_extracted"`
	TurnsSearched     int    `json:"turns_searched"`
	SessionsSearched  int    `json:"sessions_searched"`
	BatchesRun        int    `json:"batches_run"`
	ProfileSignalsPath string `json:"profile_signals_path"`
	ProfilePath        string `json:"profile_path"`
}

// DistillProfileHandler extracts behavioral signals from ply sessions and synthesizes
// them into a stable profile document via two LLM passes:
//   Pass 1 (Haiku, batched): signals → identity claims (20 per call)
//   Pass 2 (Sonnet, single): all claims → profile.md
type DistillProfileHandler struct {
	client    llm.Client
}

func NewDistillProfileHandler(client llm.Client) *DistillProfileHandler {
	return &DistillProfileHandler{client: client}
}

func (h *DistillProfileHandler) Run(ctx context.Context, cmd DistillProfileCommand) (DistillProfileResult, error) {
	if cmd.TopK <= 0 {
		cmd.TopK = 60
	}
	if cmd.MinSessions <= 0 {
		cmd.MinSessions = 1
	}
	if cmd.BatchSize <= 0 {
		cmd.BatchSize = profileBatchSize
	}

	records, err := rag.LoadPlyRecords(cmd.PlyDir)
	if err != nil {
		return DistillProfileResult{}, fmt.Errorf("distill profile: load ply: %w", err)
	}
	if len(records) == 0 {
		return DistillProfileResult{}, fmt.Errorf("distill profile: no ply records found in %s", cmd.PlyDir)
	}

	signals := rag.ExtractSignals(records, rag.SignalOpts{
		TopK:        cmd.TopK,
		MinSessions: cmd.MinSessions,
	})
	if len(signals) == 0 {
		return DistillProfileResult{}, fmt.Errorf("distill profile: no signals met min_sessions=%d threshold", cmd.MinSessions)
	}

	// Count distinct sessions for the result summary.
	sessionSet := map[string]bool{}
	for _, r := range records {
		sessionSet[r.SessionID] = true
	}

	// ── Pass 1: batch synthesis (Haiku) ──────────────────────────────────────
	var allClaims []string
	batches := chunk(signals, cmd.BatchSize)
	for _, batch := range batches {
		claims, err := h.synthesizeBatch(ctx, batch)
		if err != nil {
			return DistillProfileResult{}, fmt.Errorf("distill profile: batch synthesis: %w", err)
		}
		allClaims = append(allClaims, claims)
	}

	claimsText := strings.Join(allClaims, "\n")
	signalsPath := filepath.Join(cmd.OutputDir, "profile_signals.md")
	if err := os.WriteFile(signalsPath, []byte(buildSignalsDoc(signals, claimsText)), 0644); err != nil {
		return DistillProfileResult{}, fmt.Errorf("distill profile: write profile_signals.md: %w", err)
	}

	// ── Pass 2: reduce (Sonnet) ──────────────────────────────────────────────
	profileText, err := h.reduceClaims(ctx, claimsText)
	if err != nil {
		return DistillProfileResult{}, fmt.Errorf("distill profile: reduce: %w", err)
	}

	profilePath := filepath.Join(cmd.OutputDir, "profile.md")
	if err := os.WriteFile(profilePath, []byte(profileText), 0644); err != nil {
		return DistillProfileResult{}, fmt.Errorf("distill profile: write profile.md: %w", err)
	}

	return DistillProfileResult{
		SignalsExtracted:   len(signals),
		TurnsSearched:      len(records),
		SessionsSearched:   len(sessionSet),
		BatchesRun:         len(batches),
		ProfileSignalsPath: signalsPath,
		ProfilePath:        profilePath,
	}, nil
}

func (h *DistillProfileHandler) synthesizeBatch(ctx context.Context, signals []rag.Signal) (string, error) {
	system := `You are converting behavioral signals from conversation traces into first-person identity claims.
Each signal has: a term, how many sessions it appeared in, a return-to count, and supporting snippets.
Write exactly one claim per signal, numbered to match the input. Max 20 words per claim.
Focus on demonstrated behaviors — what this person actually does, not aspirations.
Return only the numbered list, no commentary.`

	var sb strings.Builder
	for i, s := range signals {
		fmt.Fprintf(&sb, "%d. Term: %q | sessions: %d | return_to: %d | max_depth: %d\n",
			i+1, s.Term, s.Sessions, s.ReturnTo, s.MaxDepth)
		for _, snip := range s.Snippets {
			fmt.Fprintf(&sb, "   > %s\n", snip)
		}
	}

	var out strings.Builder
	chunks := h.client.Stream(ctx, profileModel, system, []llm.Message{
		{Role: "user", Content: sb.String()},
	}, profileMaxTokens)
	for c := range chunks {
		if c.Error != nil {
			return "", c.Error
		}
		out.WriteString(c.Text)
	}
	return strings.TrimSpace(out.String()), nil
}

func (h *DistillProfileHandler) reduceClaims(ctx context.Context, claims string) (string, error) {
	system := `You are synthesizing a compact professional profile from behavioral identity claims.
Write 2-3 dense paragraphs in first person that read as a natural self-description.
Preserve technical specificity — do not generalize away domain detail.
Do not invent claims not supported by the input. Do not use bullet points.`

	user := "Synthesize these identity claims into a professional self-description:\n\n" + claims

	var out strings.Builder
	chunks := h.client.Stream(ctx, profileReduceModel, system, []llm.Message{
		{Role: "user", Content: user},
	}, profileMaxTokens)
	for c := range chunks {
		if c.Error != nil {
			return "", c.Error
		}
		out.WriteString(c.Text)
	}
	return strings.TrimSpace(out.String()), nil
}

func buildSignalsDoc(signals []rag.Signal, claims string) string {
	var sb strings.Builder
	sb.WriteString("# Profile Signals\n\n")
	sb.WriteString("<!-- auto-generated by POST /api/profile/distill — do not hand-edit -->\n\n")
	sb.WriteString("## Raw Signals\n\n")
	sb.WriteString("| # | Term | Sessions | ReturnTo | MaxDepth | Score |\n")
	sb.WriteString("|---|---|---|---|---|---|\n")
	for i, s := range signals {
		fmt.Fprintf(&sb, "| %d | `%s` | %d | %d | %d | %.1f |\n",
			i+1, s.Term, s.Sessions, s.ReturnTo, s.MaxDepth, s.Score)
	}
	sb.WriteString("\n## Synthesized Claims\n\n")
	sb.WriteString(claims)
	sb.WriteString("\n")
	return sb.String()
}

func chunk[T any](s []T, size int) [][]T {
	var out [][]T
	for len(s) > 0 {
		n := size
		if n > len(s) {
			n = len(s)
		}
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}
