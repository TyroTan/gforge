package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/rag"
)

const summarizeModel = "claude-sonnet-4-6"
const summarizeMaxTokens = 4096

// SummarizeCommand drives F9.3 ply-to-doc synthesis.
// It BM25-searches the ply corpus, sends top-k turns to the LLM with the current
// section text, and writes the proposed update to ply_sessions/.proposals/.
type SummarizeCommand struct {
	ExperimentsDir string // root dir — ply_sessions/ and target doc are relative to this
	ItemID         string // queue WorkItem.ID — used as stable proposal filename on retry
	Query          string
	TargetSection  string // exact markdown heading, e.g. "## Fork workflow — implementation detail"
	TargetFile     string // relative to ExperimentsDir, default "DESIGN.md"
	MaxRecords     int    // default 8
}

// Proposal is the parsed content of a .proposals/*.md file.
type Proposal struct {
	ID            string    `json:"id"`
	Query         string    `json:"query"`
	TargetSection string    `json:"target_section"`
	TargetFile    string    `json:"target_file"`
	SourceRecords int       `json:"source_records"`
	GeneratedAt   time.Time `json:"generated_at"`
	ProposedText  string    `json:"proposed_text"`
}

type SummarizeHandler struct {
	client llm.Client
}

func NewSummarizeHandler(client llm.Client) *SummarizeHandler {
	return &SummarizeHandler{client: client}
}

// Run executes the summarize pipeline synchronously and returns the written proposal path.
func (h *SummarizeHandler) Run(ctx context.Context, cmd SummarizeCommand) (string, error) {
	if cmd.TargetFile == "" {
		cmd.TargetFile = "DESIGN.md"
	}
	if cmd.MaxRecords <= 0 {
		cmd.MaxRecords = 8
	}

	// Load ply records and search
	plyDir := filepath.Join(cmd.ExperimentsDir, "ply_sessions")
	records, err := rag.LoadPlyRecords(plyDir)
	if err != nil {
		return "", fmt.Errorf("summarize: load ply: %w", err)
	}
	if len(records) == 0 {
		return "", fmt.Errorf("summarize: no ply records found")
	}

	idx := rag.BuildBM25Index(records)
	result := idx.Search(cmd.Query, rag.SearchOpts{K: cmd.MaxRecords, ExactBoost: 1.5, MinMatchFrac: 0.2})
	if len(result.Hits) == 0 {
		return "", fmt.Errorf("summarize: no ply records matched query %q", cmd.Query)
	}

	// Read current section from target doc
	docPath := filepath.Join(cmd.ExperimentsDir, cmd.TargetFile)
	docBytes, err := os.ReadFile(docPath)
	if err != nil {
		return "", fmt.Errorf("summarize: read %s: %w", cmd.TargetFile, err)
	}
	currentSection := extractSection(string(docBytes), cmd.TargetSection)

	// Call LLM
	system := buildSummarizeSystem()
	user := buildSummarizeUser(cmd.Query, cmd.TargetSection, currentSection, result.Hits)

	var sb strings.Builder
	for chunk := range h.client.Stream(ctx, summarizeModel, system, []llm.Message{{Role: "user", Content: user}}, summarizeMaxTokens) {
		if chunk.Error != nil {
			return "", fmt.Errorf("summarize: llm: %w", chunk.Error)
		}
		sb.WriteString(chunk.Text)
	}
	proposed := strings.TrimSpace(sb.String())
	if proposed == "" {
		return "", fmt.Errorf("summarize: LLM returned empty response")
	}

	// Write proposal file
	proposalsDir := filepath.Join(plyDir, ".proposals")
	if err := os.MkdirAll(proposalsDir, 0755); err != nil {
		return "", fmt.Errorf("summarize: mkdir proposals: %w", err)
	}

	id := proposalID(cmd.TargetSection, cmd.ItemID)
	outPath := filepath.Join(proposalsDir, id+".md")
	content := buildProposalFile(id, cmd.Query, cmd.TargetSection, cmd.TargetFile, len(result.Hits), proposed)
	if err := os.WriteFile(outPath, []byte(content), 0644); err != nil {
		return "", fmt.Errorf("summarize: write proposal: %w", err)
	}
	return outPath, nil
}

// ApplyProposal reads proposal at path, patches targetFile, returns the modified doc path.
func ApplyProposal(experimentsDir, proposalPath string) (string, error) {
	data, err := os.ReadFile(proposalPath)
	if err != nil {
		return "", fmt.Errorf("apply proposal: read: %w", err)
	}
	p, err := parseProposal(string(data))
	if err != nil {
		return "", fmt.Errorf("apply proposal: parse: %w", err)
	}

	docPath := filepath.Join(experimentsDir, p.TargetFile)
	docBytes, err := os.ReadFile(docPath)
	if err != nil {
		return "", fmt.Errorf("apply proposal: read doc: %w", err)
	}

	updated, err := replaceSection(string(docBytes), p.TargetSection, p.ProposedText)
	if err != nil {
		return "", fmt.Errorf("apply proposal: replace section: %w", err)
	}
	if err := os.WriteFile(docPath, []byte(updated), 0644); err != nil {
		return "", fmt.Errorf("apply proposal: write doc: %w", err)
	}
	return docPath, nil
}

// ── section helpers ───────────────────────────────────────────────────────────

// extractSection returns the content from heading through the next same-or-higher-level
// heading (exclusive), or to EOF. Returns empty string if heading not found.
func extractSection(doc, heading string) string {
	lines := strings.Split(doc, "\n")
	level := headingLevel(heading)
	start := -1
	for i, l := range lines {
		if strings.TrimRight(l, " \t") == heading {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	var buf []string
	for i := start; i < len(lines); i++ {
		if i > start && headingLevel(lines[i]) > 0 && headingLevel(lines[i]) <= level {
			break
		}
		buf = append(buf, lines[i])
	}
	return strings.Join(buf, "\n")
}

// replaceSection substitutes the content of heading..next-sibling with proposed.
func replaceSection(doc, heading, proposed string) (string, error) {
	lines := strings.Split(doc, "\n")
	level := headingLevel(heading)
	start := -1
	for i, l := range lines {
		if strings.TrimRight(l, " \t") == heading {
			start = i
			break
		}
	}
	if start < 0 {
		return "", fmt.Errorf("heading %q not found in document", heading)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if headingLevel(lines[i]) > 0 && headingLevel(lines[i]) <= level {
			end = i
			break
		}
	}
	var out []string
	out = append(out, lines[:start]...)
	out = append(out, strings.Split(strings.TrimRight(proposed, "\n"), "\n")...)
	if end < len(lines) {
		out = append(out, "")
		out = append(out, lines[end:]...)
	}
	return strings.Join(out, "\n"), nil
}

var headingRe = regexp.MustCompile(`^(#{1,6})\s`)

func headingLevel(line string) int {
	m := headingRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	return len(m[1])
}

// ── proposal file format ──────────────────────────────────────────────────────

func proposalID(section, itemID string) string {
	slug := strings.ToLower(headingRe.ReplaceAllString(section, ""))
	slug = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > 40 {
		slug = slug[:40]
	}
	prefix := time.Now().UTC().Format("20060102T150405Z")
	if itemID != "" {
		prefix = itemID
	}
	return prefix + "_" + slug
}

func buildProposalFile(id, query, targetSection, targetFile string, sourceRecords int, proposed string) string {
	return fmt.Sprintf(`---
id: %s
query: %q
target_section: %q
target_file: %s
source_records: %d
generated_at: %s
---

%s
`, id, query, targetSection, targetFile, sourceRecords, time.Now().UTC().Format(time.RFC3339), proposed)
}

// ParseProposal is the exported form used by server.go proposal routes.
func ParseProposal(content string) (Proposal, error) {
	return parseProposal(content)
}

func parseProposal(content string) (Proposal, error) {
	if !strings.HasPrefix(content, "---\n") {
		return Proposal{}, fmt.Errorf("missing frontmatter")
	}
	end := strings.Index(content[4:], "\n---\n")
	if end < 0 {
		return Proposal{}, fmt.Errorf("unclosed frontmatter")
	}
	front := content[4 : 4+end]
	body := strings.TrimSpace(content[4+end+5:])

	p := Proposal{ProposedText: body}
	for _, line := range strings.Split(front, "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"`)
		switch k {
		case "id":
			p.ID = v
		case "query":
			p.Query = v
		case "target_section":
			p.TargetSection = v
		case "target_file":
			p.TargetFile = v
		case "generated_at":
			p.GeneratedAt, _ = time.Parse(time.RFC3339, v)
		}
	}
	if p.TargetFile == "" {
		p.TargetFile = "DESIGN.md"
	}
	return p, nil
}

// ── prompts ───────────────────────────────────────────────────────────────────

func buildSummarizeSystem() string {
	return `You are a technical documentation writer updating a DESIGN.md section.

Rules:
- Output ONLY the updated section text, starting from the heading
- Preserve the exact heading and any <!-- sources: --> anchor immediately after it
- Be factual: only document what is evidenced in the conversation history
- Keep the same markdown style (tables, code blocks, bullet lists) as the current section
- Do not add a preamble or explanation — output the section directly`
}

func buildSummarizeUser(query, targetSection, currentSection string, hits []rag.Hit) string {
	var sb strings.Builder
	sb.WriteString("Target section: ")
	sb.WriteString(targetSection)
	sb.WriteString("\n\n")
	if currentSection != "" {
		sb.WriteString("Current content:\n```\n")
		sb.WriteString(currentSection)
		sb.WriteString("\n```\n\n")
	}
	sb.WriteString(fmt.Sprintf("Search query used: %q\n\n", query))
	sb.WriteString("Relevant conversation history (most relevant first):\n\n")
	for i, h := range hits {
		sb.WriteString(fmt.Sprintf("--- [%d] %s ---\n%s\n\n", i+1, h.Source, h.Content))
	}
	sb.WriteString("Propose an updated version of this section based on the conversation history above.")
	return sb.String()
}
