// axon-mcp: MCP stdio server exposing query_axon_docs, query_platform_docs,
// extract_profile_signals, and (gated) query_ply_sessions.
// Claude Code loads this via .mcp.json at project root.
//
// Build: go build -o axon-mcp ./cmd/axon-mcp
// Config: set AXON_ROOT env var or binary auto-detects from its location.
// Enable ply retrieval: AXON_PLY_RETRIEVAL=1 (disabled until F9.3 OpSummarize)
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tyrohunt/axon/internal/rag"
)

const (
	defaultTokenBudget = 4000
	maxTokenBudget     = 5000
	chunkSize          = 800
	maxChunks          = 20
)

// defaultCorpus covers implemented architecture, active roadmap, and operational conventions.
var defaultCorpus = []string{
	"DESIGN.md",
	"roadmap_v2.md",
	"how_to.md",
	"concept_taxonomy.md",
	"experiments_log.md",
}

// platformCorpus covers platform architecture, theory, F9 pipeline, and identity.
// Gated behind query_platform_docs — most queries don't need these.
var platformCorpus = []string{
	"PLATFORM_DESIGN.md",
	"plan_v2.md",
	"PLY_PIPELINE.md",
	"generativity_manually_distilled.md",
}

// ─── MCP protocol types ───────────────────────────────────────────────────────

type rpcRequest struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method"`
	Params  json.RawMessage  `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Result  any              `json:"result,omitempty"`
	Error   *rpcError        `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type queryArgs struct {
	Topic       string `json:"topic"`
	TokenBudget int    `json:"token_budget"`
}

type plyQueryArgs struct {
	Query    string  `json:"query"`
	TopK     int     `json:"top_k"`
	MinScore float64 `json:"min_score"`
}

type signalArgs struct {
	TopK        int `json:"top_k"`
	MinSessions int `json:"min_sessions"`
}

// ─── main ─────────────────────────────────────────────────────────────────────

func main() {
	root := resolveRoot()

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	enc := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}

		// Notifications have no id and expect no response.
		if req.ID == nil {
			continue
		}

		resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}

		switch req.Method {
		case "initialize":
			resp.Result = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "axon-rag", "version": "1.0.0"},
			}

		case "tools/list":
			tools := []any{toolDef(), platformToolDef(), signalToolDef(), suggestDocToolDef(), captureSignalToolDef(), classifySessionToolDef()}
			if os.Getenv("AXON_PLY_RETRIEVAL") == "1" {
				tools = append(tools, plyToolDef())
			}
			resp.Result = map[string]any{"tools": tools}

		case "tools/call":
			var p callParams
			if err := json.Unmarshal(req.Params, &p); err != nil {
				resp.Error = &rpcError{Code: -32602, Message: "invalid params"}
				break
			}
			switch p.Name {
			case "query_axon_docs":
				var args queryArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck — zero value is safe default
				clamp(&args.TokenBudget, defaultTokenBudget, maxTokenBudget)
				text, err := queryDocs(root, args.Topic, args.TokenBudget)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "query_platform_docs":
				var args queryArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				clamp(&args.TokenBudget, defaultTokenBudget, maxTokenBudget)
				text, err := queryPlatformDocs(root, args.Topic, args.TokenBudget)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "query_ply_sessions":
				if os.Getenv("AXON_PLY_RETRIEVAL") != "1" {
					resp.Error = &rpcError{Code: -32601, Message: "query_ply_sessions is disabled until F9.3 — set AXON_PLY_RETRIEVAL=1 to enable"}
					break
				}
				var args plyQueryArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				if args.TopK <= 0 {
					args.TopK = 10
				}
				text, err := queryPly(root, args.Query, args.TopK, args.MinScore)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "extract_profile_signals":
				var args signalArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				if args.TopK <= 0 {
					args.TopK = 40
				}
				if args.MinSessions <= 0 {
					args.MinSessions = 2
				}
				text, err := querySignals(root, args.TopK, args.MinSessions)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "suggest_doc_update":
				var args suggestDocArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				text, err := suggestDoc(root, args)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "capture_signal":
				var args captureSignalArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				text, err := captureSignal(root, args)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			case "classify_session":
				var args classifySessionArgs
				json.Unmarshal(p.Arguments, &args) //nolint:errcheck
				text, err := classifySession(root, args)
				if err != nil {
					resp.Error = &rpcError{Code: -32603, Message: err.Error()}
					break
				}
				resp.Result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": text}},
				}
			default:
				resp.Error = &rpcError{Code: -32601, Message: "unknown tool: " + p.Name}
			}

		default:
			resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
		}

		enc.Encode(resp) //nolint:errcheck
	}
}

// ─── tool definition ──────────────────────────────────────────────────────────

func toolDef() map[string]any {
	return map[string]any{
		"name": "query_axon_docs",
		"description": "Search axon design + roadmap corpus and return relevant sections. " +
			"Use for: guardrails, track conventions, roadmap items, sprint plans, concept " +
			"definitions, session rules, architecture invariants, or any project policy. " +
			"Files: DESIGN.md, roadmap_v2.md, how_to.md, concept_taxonomy.md, experiments_log.md.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"description": "Topic, question, or keyword to search for in axon docs",
				},
				"token_budget": map[string]any{
					"type":        "number",
					"description": "Max tokens to return (default 4000, max 5000)",
				},
			},
			"required": []string{"topic"},
		},
	}
}

func platformToolDef() map[string]any {
	return map[string]any{
		"name": "query_platform_docs",
		"description": "Search axon platform + theory corpus. " +
			"Use ONLY for: multi-product platform architecture (F5/F8), shell/auth design, " +
			"v2 theoretical framework, F9 ply pipeline spec, or generativity/persona questions. " +
			"Files: PLATFORM_DESIGN.md, plan_v2.md, PLY_PIPELINE.md, generativity_manually_distilled.md. " +
			"Do NOT call for session workflow, track creation, concept map, or sprint questions — use query_axon_docs.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"description": "Topic, question, or keyword to search for in platform docs",
				},
				"token_budget": map[string]any{
					"type":        "number",
					"description": "Max tokens to return (default 4000, max 5000)",
				},
			},
			"required": []string{"topic"},
		},
	}
}

// ─── RAG queries ──────────────────────────────────────────────────────────────

func queryDocs(root, topic string, tokenBudget int) (string, error) {
	return searchCorpus(root, defaultCorpus, topic, tokenBudget, "axon docs")
}

func queryPlatformDocs(root, topic string, tokenBudget int) (string, error) {
	return searchCorpus(root, platformCorpus, topic, tokenBudget, "platform docs")
}

func searchCorpus(root string, files []string, topic string, tokenBudget int, label string) (string, error) {
	chunks, err := rag.LoadMDChunksByFiles(root, files, chunkSize)
	if err != nil {
		return "", fmt.Errorf("load md chunks: %w", err)
	}
	if len(chunks) == 0 {
		return "No chunks loaded for corpus at AXON_ROOT=" + root, nil
	}

	idx := rag.BuildChunkIndex(chunks)
	r := rag.WithPRF(idx, rag.PRFOpts{TopTerms: 5})
	result := r.Search(topic, rag.SearchOpts{K: maxChunks, ExactBoost: 1.5, MinMatchFrac: 0.3})

	if len(result.Hits) == 0 {
		return fmt.Sprintf("No relevant sections found for %q in %d chunks (%s).", topic, len(chunks), label), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s — %d sections for %q [%s]:\n", label, len(result.Hits), topic, result.Mode)
	if len(result.Corrections) > 0 {
		fmt.Fprintf(&sb, "corrected: %s\n", strings.Join(result.Corrections, ", "))
	}
	if len(result.Expanded) > 0 {
		fmt.Fprintf(&sb, "prf expanded: %s\n", strings.Join(result.Expanded, ", "))
	}
	sb.WriteString("\n")

	total := 0
	for _, h := range result.Hits {
		tokens := (len(h.Content) + 3) / 4
		if total+tokens > tokenBudget {
			continue
		}
		fmt.Fprintf(&sb, "--- %s [score %.2f, ~%d tok] ---\n%s\n\n", h.Source, h.Score, tokens, h.Content)
		total += tokens
	}
	return sb.String(), nil
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func resolveRoot() string {
	if r := os.Getenv("AXON_ROOT"); r != "" {
		return r
	}
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	// Walk up from binary location until we find go.mod (axon root).
	dir := filepath.Dir(exe)
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	return filepath.Dir(exe)
}

func clamp(v *int, def, max int) {
	if *v <= 0 {
		*v = def
	}
	if *v > max {
		*v = max
	}
}

// ─── ply sessions tool ────────────────────────────────────────────────────────

func plyToolDef() map[string]any {
	return map[string]any{
		"name": "query_ply_sessions",
		"description": "BM25 search over recorded Claude Code conversation history (ply_sessions/). " +
			"Use to find prior reasoning, decisions, analogies, or discussions from past sessions. " +
			"Returns ranked turns with attribution: session, date, role, timestamp, score.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Search query — keywords or natural language",
				},
				"top_k": map[string]any{
					"type":        "number",
					"description": "Max results to return (default 10)",
				},
				"min_score": map[string]any{
					"type":        "number",
					"description": "Minimum BM25 score threshold (default 0, no filter)",
				},
			},
			"required": []string{"query"},
		},
	}
}

func queryPly(root, query string, topK int, minScore float64) (string, error) {
	plyDir := filepath.Join(root, "ply_sessions")
	records, err := rag.LoadPlyRecords(plyDir)
	if err != nil {
		return "", fmt.Errorf("load ply records: %w", err)
	}
	if len(records) == 0 {
		return "No ply session records found at " + plyDir, nil
	}

	idx := rag.BuildBM25Index(records)
	hitsPath := filepath.Join(plyDir, ".hits.jsonl")
	result := idx.Search(query, rag.SearchOpts{
		K: topK, MinScore: minScore, ExactBoost: 1.5,
		HitSink: rag.NewHitLogger(hitsPath),
	})

	if len(result.Hits) == 0 {
		return fmt.Sprintf("No results above min_score=%.2f for %q (%d turns searched).", minScore, query, len(records)), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "ply sessions — %d results for %q [%s] (%d turns searched):\n", len(result.Hits), query, result.Mode, len(records))
	if len(result.Corrections) > 0 {
		fmt.Fprintf(&sb, "corrected: %s\n", strings.Join(result.Corrections, ", "))
	}
	sb.WriteString("\n")
	for _, h := range result.Hits {
		fmt.Fprintf(&sb, "[%.2f] %s | %s\n%s\n\n", h.Score, h.Source, h.Meta["timestamp"][:19], h.Content)
	}
	return sb.String(), nil
}

// ─── profile signals tool ─────────────────────────────────────────────────────

func signalToolDef() map[string]any {
	return map[string]any{
		"name": "extract_profile_signals",
		"description": "Extract behavioral signals from ply_sessions — concepts that recur across " +
			"multiple sessions, are returned to after gaps, and sustain deep conversational engagement. " +
			"Use before constructing profile-dependent outputs (application letters, self-descriptions, " +
			"capability summaries). Returns ranked signals with sessions count, return-to score, " +
			"max depth, composite score, and supporting snippets. Zero LLM — deterministic.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"top_k": map[string]any{
					"type":        "number",
					"description": "Max signals to return (default 40)",
				},
				"min_sessions": map[string]any{
					"type":        "number",
					"description": "Minimum distinct sessions a term must appear in (default 2)",
				},
			},
		},
	}
}

func querySignals(root string, topK, minSessions int) (string, error) {
	plyDir := filepath.Join(root, "ply_sessions")
	records, err := rag.LoadPlyRecords(plyDir)
	if err != nil {
		return "", fmt.Errorf("load ply records: %w", err)
	}
	if len(records) == 0 {
		return "No ply session records found at " + plyDir, nil
	}

	signals := rag.ExtractSignals(records, rag.SignalOpts{
		TopK:        topK,
		MinSessions: minSessions,
	})
	if len(signals) == 0 {
		return fmt.Sprintf("No signals met min_sessions=%d threshold (%d turns searched).", minSessions, len(records)), nil
	}

	sessionSet := map[string]bool{}
	for _, r := range records {
		sessionSet[r.SessionID] = true
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "profile signals — top %d [min_sessions=%d] (%d turns, %d sessions):\n\n",
		len(signals), minSessions, len(records), len(sessionSet))
	for i, s := range signals {
		fmt.Fprintf(&sb, "%d. %q  score=%.1f  sessions=%d  return_to=%d  depth=%d\n",
			i+1, s.Term, s.Score, s.Sessions, s.ReturnTo, s.MaxDepth)
		if len(s.Snippets) > 0 {
			fmt.Fprintf(&sb, "   > %s\n", s.Snippets[0])
		}
	}
	return sb.String(), nil
}
