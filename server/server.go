// Package server wires all dependencies and registers routes.
// This is the composition root — the only place that knows about all packages.
// Fiber is a pure JSON API server. The React UI (ui/) handles all rendering.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/valyala/fasthttp"

	"github.com/tyrohunt/axon/core"
	"github.com/tyrohunt/axon/internal/commands"
	"github.com/tyrohunt/axon/internal/rag"
	"github.com/tyrohunt/axon/internal/config"
	"github.com/tyrohunt/axon/internal/cqrs"
	"github.com/tyrohunt/axon/internal/domain"
	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/llm/anthropic"
	"github.com/tyrohunt/axon/internal/llm/claudecli"
	"github.com/tyrohunt/axon/internal/metrics"
	"github.com/tyrohunt/axon/internal/queue"
	"github.com/tyrohunt/axon/internal/queries"
	"github.com/tyrohunt/axon/internal/store/filesystem"
)

// Config holds server configuration.
type Config struct {
	ExperimentsDir    string // absolute path to .experiments/ folder
	Port              string // e.g. "3456"
	DistDir           string // absolute path to web/dist/ (served as SPA in production)
	AnthropicAPIKey   string // ANTHROPIC_API_KEY — if empty, claudecli is used
	ClaudeCLIPath     string // absolute path to claude binary; resolved at startup via CLAUDE_CLI_PATH env var or exec.LookPath
	// DummyRoleMode gates template and A2A group access. "developer" = full access; anything else = blocked.
	// Placeholder for the real JWT RBAC gate — named DUMMY to signal it must be replaced before production.
	DummyRoleMode     string // DUMMY_ROLE_MODE: "developer" | "normal" (default "normal")
	MaxTenants        int    // AXON_MAX_TENANTS — 0 = dev mode (no worktrees), N = enable worktree registry with limit N
	ContextTokenLimit int    // AXON_CONTEXT_LIMIT — max tokens for inherited context (default 80000)
	SoftTokenLimit    int    // AXON_SOFT_LIMIT — trigger split plan above this (default 250000)
	HardTokenLimit    int    // AXON_HARD_LIMIT — hard abort above this (default 300000)
	QuestionTarget    int    // AXON_QUESTION_COUNT — target questions per session (default 8)
}

// New wires dependencies and returns a configured Fiber app.
func New(cfg Config) *fiber.App {
	// ── Stores ───────────────────────────────────────────────────────────────
	trackStore := filesystem.NewTrackStore(cfg.ExperimentsDir)

	// ── Query bus ────────────────────────────────────────────────────────────
	qryBus := cqrs.NewQueryBus()
	cqrs.RegisterQuery[queries.ListTracksQuery, queries.ListTracksResult](
		qryBus, queries.NewListTracksHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetTrackQuery, queries.GetTrackResult](
		qryBus, queries.NewGetTrackHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetTrackContextQuery, queries.GetTrackContextResult](
		qryBus, queries.NewGetTrackContextHandler(trackStore),
	)

	cqrs.RegisterQuery[queries.GetSessionQuestionsQuery, queries.GetSessionQuestionsResult](
		qryBus, queries.NewGetSessionQuestionsHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetSessionResponsesQuery, queries.GetSessionResponsesResult](
		qryBus, queries.NewGetSessionResponsesHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetSessionEvaluationsQuery, queries.GetSessionEvaluationsResult](
		qryBus, queries.NewGetSessionEvaluationsHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetSynthesisQuery, queries.GetSynthesisResult](
		qryBus, queries.NewGetSynthesisHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetMetaSynthesisQuery, queries.GetMetaSynthesisResult](
		qryBus, queries.NewGetMetaSynthesisHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetContextTokensQuery, queries.GetContextTokensResult](
		qryBus, queries.NewGetContextTokensHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.GetThreadQuery, queries.GetThreadResult](
		qryBus, queries.NewGetThreadHandler(trackStore),
	)

	// ── LLM client ───────────────────────────────────────────────────────────
	// Default: claude CLI (uses existing auth, no API key needed).
	// Override: set ANTHROPIC_API_KEY to use the HTTP API directly instead.
	var llmClient llm.Client
	if cfg.AnthropicAPIKey != "" {
		llmClient = anthropic.New(cfg.AnthropicAPIKey)
	} else {
		llmClient = claudecli.New(cfg.ClaudeCLIPath)
	}

	// ── Metrics recorder ─────────────────────────────────────────────────────
	rec, err := metrics.New(cfg.ExperimentsDir)
	if err != nil {
		panic("axon: metrics init: " + err.Error())
	}

	// ── Command bus ──────────────────────────────────────────────────────────
	cmdBus := cqrs.NewCommandBus()
	createTrackHandler := commands.NewCreateTrackHandler(trackStore)

	cqrs.Register[commands.UpdateContextCommand](
		cmdBus, commands.NewUpdateContextHandler(trackStore),
	)

	convTurnHandler := commands.NewConversationTurnHandler(trackStore, llmClient, cfg.ContextTokenLimit)
	indexConvHandler := commands.NewIndexConversationHandler(trackStore, llmClient, rec)

	cqrs.RegisterQuery[queries.GetConversationQuery, queries.GetConversationResult](
		qryBus, queries.NewGetConversationHandler(trackStore),
	)
	cqrs.RegisterQuery[queries.ListConversationsQuery, queries.ListConversationsResult](
		qryBus, queries.NewListConversationsHandler(trackStore),
	)

	createSessionHandler := commands.NewCreateSessionHandler(trackStore)
	generateQuestionsHandler := commands.NewGenerateQuestionsHandler(trackStore, llmClient, cfg.ContextTokenLimit, cfg.SoftTokenLimit, cfg.HardTokenLimit, cfg.QuestionTarget, rec)
	submitResponsesHandler := commands.NewSubmitResponsesHandler(trackStore)
	evaluateResponsesHandler := commands.NewEvaluateResponsesHandler(trackStore, llmClient, rec)
	generateSynthesisHandler := commands.NewGenerateSynthesisHandler(trackStore, llmClient, rec)
	applySynthesisHandler := commands.NewApplySynthesisHandler(trackStore)
	metaSynthesisHandler := commands.NewMetaSynthesisHandler(trackStore, llmClient, rec)
	applyMetaSynthesisHandler := commands.NewApplyMetaSynthesisHandler(trackStore)
	compactFileHandler := commands.NewCompactFileHandler(trackStore, llmClient, rec)
	distillThreadsHandler := commands.NewDistillThreadsHandler(trackStore, llmClient)
	distillProfileHandler := commands.NewDistillProfileHandler(llmClient)
	cqrs.Register[commands.DuplicateTrackCommand](
		cmdBus, commands.NewDuplicateTrackHandler(trackStore, distillThreadsHandler),
	)
	mergeTracksHandler := commands.NewMergeTracksHandler(trackStore, distillThreadsHandler)
	analyzeJobHandler := commands.NewAnalyzeJobHandler(trackStore, llmClient)
	threadTurnHandler := commands.NewThreadTurnHandler(trackStore, llmClient, cfg.ContextTokenLimit)
	detectStateHandler := commands.NewDetectLearnerStateHandler(trackStore, llmClient)

	// ── Pipeline queue ───────────────────────────────────────────────────────
	pipelineStore := queue.NewJSONLStore(cfg.ExperimentsDir)
	gitCommitter := queue.NewGitCommitter(cfg.ExperimentsDir)

	// WorktreeRegistry is only active when AXON_MAX_TENANTS > 0 (multi-tenant mode).
	// nil = dev mode: all operations run against the main repo, no branch isolation.
	var worktreeRegistry *queue.WorktreeRegistry
	if cfg.MaxTenants > 0 {
		worktreeBaseDir := filepath.Join(cfg.ExperimentsDir, ".worktrees")
		worktreeRegistry = queue.NewWorktreeRegistry(cfg.ExperimentsDir, worktreeBaseDir, cfg.MaxTenants)
		log.Printf("server: worktree registry enabled (max_tenants=%d, base=%s)", cfg.MaxTenants, worktreeBaseDir)
	}

	centralQueue := queue.NewCentralQueue(pipelineStore, gitCommitter, worktreeRegistry)
	registerQueueHandlers(centralQueue, queueDeps{
		store:                    trackStore,
		gitCommitter:             gitCommitter,
		experimentsDir:           cfg.ExperimentsDir,
		evaluateResponsesHandler: evaluateResponsesHandler,
		generateSynthesisHandler: generateSynthesisHandler,
		applySynthesisHandler:    applySynthesisHandler,
		generateQuestionsHandler: generateQuestionsHandler,
		distillThreadsHandler:    distillThreadsHandler,
		compactFileHandler:       compactFileHandler,
		summarizeHandler:         commands.NewSummarizeHandler(llmClient),
		extractVocabHandler:      commands.NewExtractVocabHandler(trackStore, llmClient),
		centralQueue:             centralQueue,
	})
	go centralQueue.Run(context.Background())

	// ── Fiber app ────────────────────────────────────────────────────────────
	app := fiber.New(fiber.Config{
		AppName: "Axon",
	})
	app.Use(recover.New())
	app.Use(logger.New())

	// ── API routes ───────────────────────────────────────────────────────────
	api := app.Group("/api")
	registerQueueRoutes(api, centralQueue, pipelineStore, cfg.DummyRoleMode)

	// GET /api/config — server limits + role mode.
	api.Get("/config", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"context_token_limit": cfg.ContextTokenLimit,
			"soft_token_limit":    cfg.SoftTokenLimit,
			"hard_token_limit":    cfg.HardTokenLimit,
			"role_mode":           cfg.DummyRoleMode,
		})
	})

	// GET /api/config/levels — full difficulty level matrix + active resolved level.
	api.Get("/config/levels", func(c *fiber.Ctx) error {
		ordered := make([]fiber.Map, 0, len(config.LevelOrder))
		for _, name := range config.LevelOrder {
			l := config.Levels[name]
			entry := fiber.Map{
				"name":             l.Name,
				"score":            l.Score,
				"bloom_delta":      l.BloomDelta,
				"difficulty_floor": l.DifficultyFloor,
				"time_multiplier":  l.TimeMultiplier,
				"format_bias":      l.FormatBias,
			}
			if l.CrossBranchWeight != nil {
				entry["cross_branch_weight"] = *l.CrossBranchWeight
			}
			ordered = append(ordered, entry)
		}
		configLevel := config.ActiveLevel()
		return c.JSON(fiber.Map{
			"levels":            ordered,
			"axon_config_score": configLevel.Score,
			"axon_config_name":  configLevel.Name,
		})
	})

	// GET /api/learner-path — full append-only traversal log.
	api.Get("/learner-path", func(c *fiber.Ctx) error {
		entries, err := trackStore.ReadPathEntries(c.Context())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if entries == nil {
			entries = []domain.PathEntry{}
		}
		return c.JSON(fiber.Map{"entries": entries, "count": len(entries)})
	})

	// GET /api/tracks/:id/difficulty-preview?level=<name>
	// Deterministic — no LLM. Returns predicted question distribution given level + concept map.
	api.Get("/tracks/:id/difficulty-preview", func(c *fiber.Ctx) error {
		levelName := c.Query("level", "")
		var level config.LevelConfig
		if levelName == "" {
			level = config.ActiveLevel()
		} else {
			l, ok := config.Levels[levelName]
			if !ok {
				return fiber.NewError(fiber.StatusBadRequest,
					"unknown level — valid values: recall, easy, default, medium, hard, intense, extreme")
			}
			level = l
		}
		cm, err := trackStore.GetEffectiveConceptMap(c.Context(), c.Params("id"))
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}

		type conceptPreview struct {
			Index           int     `json:"index"`
			Name            string  `json:"name"`
			Branch          string  `json:"branch"`
			BloomCurrent    int     `json:"bloom_current"`
			EffectiveTarget int     `json:"effective_target"`
			DifficultyFloor float64 `json:"difficulty_floor"`
			Eligible        bool    `json:"eligible"`
		}

		var previews []conceptPreview
		totalEligible := 0
		bloomSum := 0
		for _, concept := range cm.Concepts {
			target := concept.BloomCurrent + level.BloomDelta
			if target < 1 {
				target = 1
			}
			if target > 6 {
				target = 6
			}
			eligible := target <= concept.BloomTarget || concept.ExplorationUnlocked
			if eligible {
				totalEligible++
				bloomSum += target
			}
			previews = append(previews, conceptPreview{
				Index:           concept.Index,
				Name:            concept.Name,
				Branch:          concept.Branch,
				BloomCurrent:    concept.BloomCurrent,
				EffectiveTarget: target,
				DifficultyFloor: level.DifficultyFloor,
				Eligible:        eligible,
			})
		}

		avgBloom := 0.0
		if totalEligible > 0 {
			avgBloom = float64(bloomSum) / float64(totalEligible)
		}

		defaultLevel := config.Levels["default"]
		defaultBloomSum := 0
		defaultEligible := 0
		for _, concept := range cm.Concepts {
			t := concept.BloomCurrent + defaultLevel.BloomDelta
			if t < 1 {
				t = 1
			}
			if t > 6 {
				t = 6
			}
			if t <= concept.BloomTarget || concept.ExplorationUnlocked {
				defaultEligible++
				defaultBloomSum += t
			}
		}
		defaultAvgBloom := 0.0
		if defaultEligible > 0 {
			defaultAvgBloom = float64(defaultBloomSum) / float64(defaultEligible)
		}

		return c.JSON(fiber.Map{
			"track_id":              c.Params("id"),
			"level":                 level.Name,
			"total_concepts":        len(cm.Concepts),
			"eligible_concepts":     totalEligible,
			"avg_effective_bloom":   avgBloom,
			"difficulty_floor":      level.DifficultyFloor,
			"format_bias":           level.FormatBias,
			"time_multiplier":       level.TimeMultiplier,
			"vs_default_bloom_delta": avgBloom - defaultAvgBloom,
			"vs_default_difficulty_delta": level.DifficultyFloor - defaultLevel.DifficultyFloor,
			"concepts":              previews,
		})
	})

	// GET /api/metrics — aggregated event counts + last 50 events with timestamps and track context.
	api.Get("/metrics", func(c *fiber.Ctx) error {
		return c.JSON(rec.Snapshot(50))
	})

	// GET /api/ply/stats — summary of captured ply_sessions conversation history.
	api.Get("/ply/stats", func(c *fiber.Ctx) error {
		plyDir := filepath.Join(cfg.ExperimentsDir, "ply_sessions")
		records, err := rag.LoadPlyRecords(plyDir)
		if err != nil {
			return c.JSON(map[string]any{"sessions": 0, "turns": 0, "error": err.Error()})
		}
		byRole := map[string]int{}
		sessionTurns := map[string]map[string]any{} // key: sessionID
		for _, r := range records {
			byRole[r.Role]++
			if _, ok := sessionTurns[r.SessionID]; !ok {
				sessionTurns[r.SessionID] = map[string]any{
					"session_id": r.SessionID,
					"date":       r.Date,
					"turns":      0,
				}
			}
			sessionTurns[r.SessionID]["turns"] = sessionTurns[r.SessionID]["turns"].(int) + 1
		}
		sessions := make([]map[string]any, 0, len(sessionTurns))
		for _, v := range sessionTurns {
			sessions = append(sessions, v)
		}

		const hitThreshold = 3
		hitsPath := filepath.Join(plyDir, ".hits.jsonl")
		summaries, _ := rag.LoadHitSummaries(hitsPath, records)
		topRecords := summaries
		if len(topRecords) > 10 {
			topRecords = topRecords[:10]
		}
		var promotionQueue []rag.HitSummary
		for _, s := range summaries {
			if s.HitCount >= hitThreshold {
				promotionQueue = append(promotionQueue, s)
			}
		}

		return c.JSON(map[string]any{
			"turns":           len(records),
			"sessions":        len(sessionTurns),
			"by_role":         byRole,
			"sessions_list":   sessions,
			"top_records":     topRecords,
			"promotion_queue": promotionQueue,
		})
	})

	// ── F9.3 proposal routes ──────────────────────────────────────────────────

	// GET /api/ply/proposals — list pending proposal files
	api.Get("/ply/proposals", func(c *fiber.Ctx) error {
		proposalsDir := filepath.Join(cfg.ExperimentsDir, "ply_sessions", ".proposals")
		entries, err := os.ReadDir(proposalsDir)
		if err != nil {
			if os.IsNotExist(err) {
				return c.JSON(fiber.Map{"proposals": []any{}})
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		type proposalMeta struct {
			ID            string `json:"id"`
			Query         string `json:"query"`
			TargetSection string `json:"target_section"`
			TargetFile    string `json:"target_file"`
			GeneratedAt   string `json:"generated_at"`
			Snippet       string `json:"snippet"`
		}
		var list []proposalMeta
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(proposalsDir, e.Name()))
			if err != nil {
				continue
			}
			p, err := commands.ParseProposal(string(data))
			if err != nil {
				continue
			}
			snippet := p.ProposedText
			if len(snippet) > 300 {
				snippet = snippet[:300] + "…"
			}
			list = append(list, proposalMeta{
				ID:            p.ID,
				Query:         p.Query,
				TargetSection: p.TargetSection,
				TargetFile:    p.TargetFile,
				GeneratedAt:   p.GeneratedAt.Format(time.RFC3339),
				Snippet:       snippet,
			})
		}
		return c.JSON(fiber.Map{"proposals": list})
	})

	// POST /api/ply/proposals/:id/approve — patch target doc + commit, delete proposal
	api.Post("/ply/proposals/:id/approve", func(c *fiber.Ctx) error {
		id := c.Params("id")
		proposalPath := filepath.Join(cfg.ExperimentsDir, "ply_sessions", ".proposals", id+".md")
		docPath, err := commands.ApplyProposal(cfg.ExperimentsDir, proposalPath)
		if err != nil {
			if os.IsNotExist(err) {
				return fiber.NewError(fiber.StatusNotFound, "proposal not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		_ = os.Remove(proposalPath)
		rel, _ := filepath.Rel(cfg.ExperimentsDir, docPath)
		commitDirect(gitCommitter, []string{rel}, "ply_proposal_approve", id)
		return c.JSON(fiber.Map{"ok": true, "patched_file": rel, "proposal_id": id})
	})

	// POST /api/ply/proposals/:id/reject — delete proposal, no doc change
	api.Post("/ply/proposals/:id/reject", func(c *fiber.Ctx) error {
		id := c.Params("id")
		proposalPath := filepath.Join(cfg.ExperimentsDir, "ply_sessions", ".proposals", id+".md")
		if err := os.Remove(proposalPath); err != nil {
			if os.IsNotExist(err) {
				return fiber.NewError(fiber.StatusNotFound, "proposal not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(fiber.Map{"ok": true, "proposal_id": id})
	})

	// ── F9.5 signal routes ────────────────────────────────────────────────────

	// GET /api/ply/signals?status=pending — list classified generativity signals.
	// Deduplicates by ID across all *.signals.jsonl files; latest entry wins.
	api.Get("/ply/signals", func(c *fiber.Ctx) error {
		signalsDir := filepath.Join(cfg.ExperimentsDir, "ply_sessions", ".signals")
		statusFilter := c.Query("status") // empty = all

		type Signal struct {
			ID             string   `json:"id"`
			Type           string   `json:"type"`
			Summary        string   `json:"summary"`
			Detail         string   `json:"detail,omitempty"`
			SourceTurns    []int    `json:"source_turns,omitempty"`
			SessionID      string   `json:"session_id,omitempty"`
			RelatedSection string   `json:"related_doc_section,omitempty"`
			GapReason      string   `json:"gap_reason,omitempty"`
			FrontierDef    string   `json:"frontier_definition,omitempty"`
			FrontierSource string   `json:"frontier_source,omitempty"`
			Priority       string   `json:"priority"`
			Status         string   `json:"status"`
			CapturedAt     string   `json:"captured_at"`
		}

		entries, err := os.ReadDir(signalsDir)
		if err != nil {
			if os.IsNotExist(err) {
				return c.JSON(fiber.Map{"signals": []any{}})
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}

		// latest entry per ID wins
		byID := map[string]Signal{}
		order := []string{}
		for _, e := range entries {
			if e.IsDir() || (!strings.HasSuffix(e.Name(), ".jsonl")) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(signalsDir, e.Name()))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var s Signal
				if err := json.Unmarshal([]byte(line), &s); err != nil || s.ID == "" {
					continue
				}
				if _, seen := byID[s.ID]; !seen {
					order = append(order, s.ID)
				}
				byID[s.ID] = s
			}
		}

		var list []Signal
		for _, id := range order {
			s := byID[id]
			if statusFilter != "" && s.Status != statusFilter {
				continue
			}
			list = append(list, s)
		}
		if list == nil {
			list = []Signal{}
		}
		return c.JSON(fiber.Map{"signals": list, "total": len(list)})
	})

	// POST /api/ply/signals/:id/dismiss — append dismissed record to pending.jsonl
	api.Post("/ply/signals/:id/dismiss", func(c *fiber.Ctx) error {
		id := c.Params("id")
		signalsDir := filepath.Join(cfg.ExperimentsDir, "ply_sessions", ".signals")
		pendingPath := filepath.Join(signalsDir, "pending.jsonl")

		if err := os.MkdirAll(signalsDir, 0755); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		record := map[string]string{"id": id, "status": "dismissed", "captured_at": time.Now().UTC().Format(time.RFC3339)}
		data, _ := json.Marshal(record)
		f, err := os.OpenFile(pendingPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		defer f.Close()
		f.Write(append(data, '\n')) //nolint:errcheck
		return c.JSON(fiber.Map{"ok": true, "id": id, "status": "dismissed"})
	})

	// POST /api/rag/compare — run naive, bm25, and bm25+prf side-by-side on the same query.
	// Body: { "query": "...", "k": 5 }
	// Returns: { "naive": SearchResult, "bm25": SearchResult, "bm25_prf": SearchResult, "diff": {...} }
	api.Post("/rag/compare", func(c *fiber.Ctx) error {
		var body struct {
			Query string `json:"query"`
			K     int    `json:"k"`
		}
		if err := c.BodyParser(&body); err != nil || body.Query == "" {
			return fiber.NewError(fiber.StatusBadRequest, "query is required")
		}
		if body.K <= 0 {
			body.K = 5
		}
		chunks, err := rag.LoadMDChunks(cfg.ExperimentsDir, 800)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		opts := rag.SearchOpts{K: body.K, ExactBoost: 1.5, MinMatchFrac: 0.3}
		idx := rag.BuildChunkIndex(chunks)

		naive := rag.NewNaiveRetriever(chunks).Search(body.Query, rag.SearchOpts{K: body.K})
		bm25 := rag.Retriever(idx).Search(body.Query, opts)
		bm25prf := rag.WithPRF(idx, rag.PRFOpts{TopTerms: 5}).Search(body.Query, opts)

		// diff: which sources appear only in naive vs only in bm25_prf
		naiveSources := sourceSet(naive.Hits)
		prfSources := sourceSet(bm25prf.Hits)
		onlyNaive := setDiff(naiveSources, prfSources)
		onlyPRF := setDiff(prfSources, naiveSources)

		return c.JSON(map[string]any{
			"naive":    naive,
			"bm25":     bm25,
			"bm25_prf": bm25prf,
			"diff": map[string]any{
				"overlap":    len(naiveSources) - len(onlyNaive),
				"only_naive": onlyNaive,
				"only_bm25":  onlyPRF,
			},
		})
	})

	// GET /api/profile/signals — extract behavioral signals from ply_sessions (zero LLM).
	// Query params: top_k (default 60), min_sessions (default 2)
	api.Get("/profile/signals", func(c *fiber.Ctx) error {
		topK, _ := strconv.Atoi(c.Query("top_k", "60"))
		minSessions, _ := strconv.Atoi(c.Query("min_sessions", "2"))
		plyDir := filepath.Join(cfg.ExperimentsDir, "ply_sessions")
		records, err := rag.LoadPlyRecords(plyDir)
		if err != nil {
			return c.JSON(map[string]any{"signals": nil, "error": err.Error()})
		}
		signals := rag.ExtractSignals(records, rag.SignalOpts{
			TopK:        topK,
			MinSessions: minSessions,
		})
		sessionSet := map[string]bool{}
		for _, r := range records {
			sessionSet[r.SessionID] = true
		}
		return c.JSON(map[string]any{
			"signals":           signals,
			"total":             len(signals),
			"turns_searched":    len(records),
			"sessions_searched": len(sessionSet),
		})
	})

	// POST /api/profile/distill — extract signals + LLM batch synthesis → profile_signals.md + profile.md
	// Body (all optional): { "top_k": 60, "min_sessions": 2, "batch_size": 20 }
	api.Post("/profile/distill", func(c *fiber.Ctx) error {
		var body struct {
			TopK        int `json:"top_k"`
			MinSessions int `json:"min_sessions"`
			BatchSize   int `json:"batch_size"`
		}
		c.BodyParser(&body) //nolint:errcheck — zero values are safe defaults
		result, err := distillProfileHandler.Run(c.Context(), commands.DistillProfileCommand{
			PlyDir:      filepath.Join(cfg.ExperimentsDir, "ply_sessions"),
			OutputDir:   cfg.ExperimentsDir,
			TopK:        body.TopK,
			MinSessions: body.MinSessions,
			BatchSize:   body.BatchSize,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	api.Get("/tracks", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.ListTracksQuery, queries.ListTracksResult](
			c.Context(), qryBus, queries.ListTracksQuery{},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	api.Get("/tracks/:id", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.GetTrackQuery, queries.GetTrackResult](
			c.Context(), qryBus, queries.GetTrackQuery{TrackID: c.Params("id")},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/tracks — create a new root track.
	// Blank:  { "branches": ["RAG Architecture", "LLM Systems"] }
	// Clone:  { "source_id": "track_1" }  — copies concept map + context from source
	// Clone with rename: { "source_id": "track_1", "branches": ["New Branch"] }
	api.Post("/tracks", func(c *fiber.Ctx) error {
		var body struct {
			Branches []string `json:"branches"`
			SourceID string   `json:"source_id"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		result, err := createTrackHandler.Handle(c.Context(), commands.CreateTrackCommand{
			Branches:      body.Branches,
			SourceTrackID: body.SourceID,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		commitDirect(gitCommitter, []string{result.NewTrackID}, "create_track", result.NewTrackID)
		return c.Status(fiber.StatusCreated).JSON(result)
	})

	api.Post("/tracks/:id/fork", func(c *fiber.Ctx) error {
		// Predict the new track ID before dispatch (NextTrackID is deterministic;
		// no concurrent writers, so the handler will claim the same slot).
		newID, err := trackStore.NextTrackID(c.Params("id"))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if err := cmdBus.Dispatch(c.Context(), commands.DuplicateTrackCommand{
			SourceTrackID: c.Params("id"),
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"new_track_id": newID})
	})

	// POST /api/tracks/merge — create a composite track from multiple source tracks.
	// Body: { "source_ids": ["track_1", "track_2"], "parent_id": "" }
	api.Post("/tracks/merge", func(c *fiber.Ctx) error {
		var body struct {
			SourceIDs []string `json:"source_ids"`
			ParentID  string   `json:"parent_id"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		if len(body.SourceIDs) < 2 {
			return fiber.NewError(fiber.StatusBadRequest, "source_ids must contain at least 2 track IDs")
		}
		result, err := mergeTracksHandler.Handle(c.Context(), commands.MergeTracksCommand{
			SourceIDs: body.SourceIDs,
			ParentID:  body.ParentID,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusCreated).JSON(result)
	})

	api.Get("/tracks/:id/context", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.GetTrackContextQuery, queries.GetTrackContextResult](
			c.Context(), qryBus, queries.GetTrackContextQuery{TrackID: c.Params("id")},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	api.Put("/tracks/:id/context/:filename", func(c *fiber.Ctx) error {
		// Body may be plain text or {"content":"..."} JSON — accept both.
		content := string(c.Body())
		var jsonBody struct {
			Content string `json:"content"`
		}
		if err := c.BodyParser(&jsonBody); err == nil && jsonBody.Content != "" {
			content = jsonBody.Content
		}
		if err := cmdBus.Dispatch(c.Context(), commands.UpdateContextCommand{
			TrackID:  c.Params("id"),
			Filename: c.Params("filename"),
			Content:  content,
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.SendStatus(fiber.StatusNoContent)
	})

	// POST /api/tracks/:id/context/:filename/compact — SSE stream.
	// Body (optional JSON): { "target_tokens": 5000 }
	api.Post("/tracks/:id/context/:filename/compact", func(c *fiber.Ctx) error {
		var body struct {
			TargetTokens int `json:"target_tokens"`
		}
		_ = json.Unmarshal(c.Body(), &body)
		chunks := compactFileHandler.Stream(c.Context(), commands.CompactFileCommand{
			TrackID:      c.Params("id"),
			Filename:     c.Params("filename"),
			TargetTokens: body.TargetTokens,
		})
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// POST /api/tracks/:id/distill-threads — SSE stream.
	// Reads all tutoring threads across all sessions, extracts learning signal,
	// writes context/session_insights.snapshot.md.
	api.Post("/tracks/:id/distill-threads", func(c *fiber.Ctx) error {
		chunks := distillThreadsHandler.Stream(c.Context(), commands.DistillThreadsCommand{
			TrackID: c.Params("id"),
		})
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// POST /api/tracks/:id/context/import-job — SSE stream.
	// Body: { "role_label": "ragflow_expert", "job_text": "..." }
	// Analyzes a raw job description and writes {role}.job.md to context/.
	// Done event carries the written filename in the session_id field.
	api.Post("/tracks/:id/context/import-job", func(c *fiber.Ctx) error {
		var body struct {
			RoleLabel string `json:"role_label"`
			JobText   string `json:"job_text"`
		}
		if err := json.Unmarshal(c.Body(), &body); err != nil || strings.TrimSpace(body.JobText) == "" {
			return c.Status(400).JSON(fiber.Map{"error": "job_text is required"})
		}
		chunks := analyzeJobHandler.Stream(c.Context(), commands.AnalyzeJobCommand{
			TrackID:   c.Params("id"),
			RoleLabel: body.RoleLabel,
			JobText:   body.JobText,
		})
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done", "filename": chunk.SessionID})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// GET /api/tracks/:id/split-plan — returns the parsed split plan, or null if none.
	api.Get("/tracks/:id/split-plan", func(c *fiber.Ctx) error {
		plan, err := trackStore.ReadSplitPlan(c.Context(), c.Params("id"))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(fiber.Map{"split_plan": plan})
	})

	// POST /api/tracks/:id/sessions — allocate a new session directory.
	// Body (optional JSON): { "shard_id": "shard_1" }
	api.Post("/tracks/:id/sessions", func(c *fiber.Ctx) error {
		var body struct {
			ShardID string `json:"shard_id"`
		}
		// Ignore parse errors — empty body means no shard (full context).
		_ = json.Unmarshal(c.Body(), &body)
		result, err := createSessionHandler.Handle(c.Context(), commands.CreateSessionCommand{
			TrackID: c.Params("id"),
			ShardID: body.ShardID,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		commitDirect(gitCommitter, []string{c.Params("id")}, "create_session",
			fmt.Sprintf("%s/session_%03d", c.Params("id"), result.SessionNumber))
		return c.Status(fiber.StatusCreated).JSON(result)
	})

	// GET /api/tracks/:id/sessions/:num/questions — returns empty array if not yet generated.
	api.Get("/tracks/:id/sessions/:num/questions", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := cqrs.Ask[queries.GetSessionQuestionsQuery, queries.GetSessionQuestionsResult](
			c.Context(), qryBus, queries.GetSessionQuestionsQuery{
				TrackID: c.Params("id"), SessionNumber: num,
			},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/tracks/:id/sessions/:num/questions/generate — SSE stream.
	api.Post("/tracks/:id/sessions/:num/questions/generate", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		chunks := generateQuestionsHandler.Stream(c.Context(), commands.GenerateQuestionsCommand{
			TrackID: c.Params("id"), SessionNumber: num,
		})

		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")

		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// POST /api/tracks/:id/sessions/:num/questions/generate-horizon — enqueues the 3-level
	// horizon pipeline (extreme → intense → normal → vocab extraction).
	// Gated to DUMMY_ROLE_MODE=developer.
	api.Post("/tracks/:id/sessions/:num/questions/generate-horizon", func(c *fiber.Ctx) error {
		if cfg.DummyRoleMode != "developer" {
			return fiber.NewError(fiber.StatusForbidden, "horizon generation requires DUMMY_ROLE_MODE=developer")
		}
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		trackID := c.Params("id")
		p := queue.GenerateQuestionsPayload{
			TrackID:       trackID,
			SessionNumber: num,
			LevelOverride: "extreme",
			OutputFile:    "01_questions_extreme.json",
		}
		b, _ := json.Marshal(p)
		key := fmt.Sprintf("horizon-extreme-%s-%d", trackID, num)
		res, err := centralQueue.Enqueue(c.Context(), queue.EnqueueRequest{
			IdempotencyKey: key,
			Operation:      queue.OpGenerateQuestionsHorizon,
			Payload:        json.RawMessage(b),
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"job_id": res.ID,
			"status": "accepted",
		})
	})

	// GET /api/tracks/:id/sessions/:num/vocab-terms — returns 05_vocab_terms.json content.
	// Returns {terms: []} if vocab extraction has not run yet.
	api.Get("/tracks/:id/sessions/:num/vocab-terms", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		data, _ := trackStore.ReadSessionFile(c.Context(), c.Params("id"), num, "05_vocab_terms.json")
		if len(data) == 0 {
			return c.JSON(fiber.Map{"terms": []any{}})
		}
		var terms []domain.VocabTerm
		if err := json.Unmarshal(data, &terms); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "vocab terms: parse error")
		}
		return c.JSON(fiber.Map{"terms": terms})
	})

	// POST /api/tracks/:id/sessions/:num/responses — batch save responses.
	api.Post("/tracks/:id/sessions/:num/responses", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		var responses []domain.Response
		if err := json.Unmarshal(c.Body(), &responses); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		if err := submitResponsesHandler.Handle(c.Context(), commands.SubmitResponsesCommand{
			TrackID:       c.Params("id"),
			SessionNumber: num,
			Responses:     responses,
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		commitDirect(gitCommitter, []string{c.Params("id")}, "submit_responses",
			fmt.Sprintf("%s/session_%03d", c.Params("id"), num))
		return c.SendStatus(fiber.StatusNoContent)
	})

	// GET /api/tracks/:id/sessions/:num/responses
	api.Get("/tracks/:id/sessions/:num/responses", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := cqrs.Ask[queries.GetSessionResponsesQuery, queries.GetSessionResponsesResult](
			c.Context(), qryBus, queries.GetSessionResponsesQuery{
				TrackID: c.Params("id"), SessionNumber: num,
			},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return c.JSON(result)
	})

	// GET /api/tracks/:id/sessions/:num/evaluations — returns empty array if not yet evaluated.
	api.Get("/tracks/:id/sessions/:num/evaluations", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := cqrs.Ask[queries.GetSessionEvaluationsQuery, queries.GetSessionEvaluationsResult](
			c.Context(), qryBus, queries.GetSessionEvaluationsQuery{
				TrackID: c.Params("id"), SessionNumber: num,
			},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/tracks/:id/sessions/:num/evaluate — SSE evaluation stream.
	api.Post("/tracks/:id/sessions/:num/evaluate", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		chunks := evaluateResponsesHandler.Stream(c.Context(), commands.EvaluateResponsesCommand{
			TrackID: c.Params("id"), SessionNumber: num,
		})

		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")

		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// GET /api/tracks/:id/sessions/:num/synthesis
	api.Get("/tracks/:id/sessions/:num/synthesis", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := cqrs.Ask[queries.GetSynthesisQuery, queries.GetSynthesisResult](
			c.Context(), qryBus, queries.GetSynthesisQuery{
				TrackID: c.Params("id"), SessionNumber: num,
			},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/tracks/:id/sessions/:num/synthesize — SSE synthesis stream.
	api.Post("/tracks/:id/sessions/:num/synthesize", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		chunks := generateSynthesisHandler.Stream(c.Context(), commands.GenerateSynthesisCommand{
			TrackID: c.Params("id"), SessionNumber: num,
		})

		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")

		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// POST /api/tracks/:id/sessions/:num/apply-synthesis — idempotent.
	api.Post("/tracks/:id/sessions/:num/apply-synthesis", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		if err := applySynthesisHandler.Handle(c.Context(), commands.ApplySynthesisCommand{
			TrackID: c.Params("id"), SessionNumber: num,
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.SendStatus(fiber.StatusNoContent)
	})

	// POST /api/tracks/:id/sessions/:num/detect-state — infer composite learner state,
	// patch synthesis with composite_state + nudge_suggestion. Returns updated synthesis.
	api.Post("/tracks/:id/sessions/:num/detect-state", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		synthesis, err := detectStateHandler.Handle(c.Context(), commands.DetectLearnerStateCommand{
			TrackID: c.Params("id"), SessionNumber: num,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(synthesis)
	})

	// GET /api/tracks/:id/meta-synthesis — returns meta_synthesis.json or null.
	api.Get("/tracks/:id/meta-synthesis", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.GetMetaSynthesisQuery, queries.GetMetaSynthesisResult](
			c.Context(), qryBus, queries.GetMetaSynthesisQuery{TrackID: c.Params("id")},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// GET /api/tracks/:id/meta-synthesis/readiness — returns missing shards.
	api.Get("/tracks/:id/meta-synthesis/readiness", func(c *fiber.Ctx) error {
		missing, err := metaSynthesisHandler.ReadinessCheck(c.Context(), c.Params("id"))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(fiber.Map{"missing_shards": missing, "ready": len(missing) == 0})
	})

	// POST /api/tracks/:id/meta-synthesis/generate — SSE stream.
	api.Post("/tracks/:id/meta-synthesis/generate", func(c *fiber.Ctx) error {
		chunks := metaSynthesisHandler.Stream(c.Context(), commands.MetaSynthesisCommand{
			TrackID: c.Params("id"),
		})
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]string{"type": "done"})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// POST /api/tracks/:id/meta-synthesis/apply — idempotent.
	api.Post("/tracks/:id/meta-synthesis/apply", func(c *fiber.Ctx) error {
		if err := applyMetaSynthesisHandler.Handle(c.Context(), commands.ApplyMetaSynthesisCommand{
			TrackID: c.Params("id"),
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.SendStatus(fiber.StatusNoContent)
	})

	// GET /api/tracks/:id/sessions/:num/threads/:qid — load thread history for one question.
	api.Get("/tracks/:id/sessions/:num/threads/:qid", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := cqrs.Ask[queries.GetThreadQuery, queries.GetThreadResult](
			c.Context(), qryBus, queries.GetThreadQuery{
				TrackID:       c.Params("id"),
				SessionNumber: num,
				QuestionID:    c.Params("qid"),
			},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// GET /api/tracks/:id/sessions/:num/threads/:qid/preview — dry-run seed context.
	api.Get("/tracks/:id/sessions/:num/threads/:qid/preview", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		result, err := threadTurnHandler.Preview(c.Context(), c.Params("id"), num, c.Params("qid"))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/tracks/:id/sessions/:num/threads/:qid — send a message (SSE stream).
	// Body (optional JSON): { "message": "why is option B wrong?" }
	// Empty/absent message seeds the conversation from the evaluation.
	api.Post("/tracks/:id/sessions/:num/threads/:qid", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		var body struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(c.Body(), &body)

		chunks := threadTurnHandler.Stream(c.Context(), commands.ThreadTurnCommand{
			TrackID:       c.Params("id"),
			SessionNumber: num,
			QuestionID:    c.Params("qid"),
			UserMessage:   body.Message,
		})
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Set("Transfer-Encoding", "chunked")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			for chunk := range chunks {
				var payload []byte
				if chunk.Error != nil {
					payload, _ = json.Marshal(map[string]string{"type": "error", "message": chunk.Error.Error()})
				} else if chunk.Done {
					payload, _ = json.Marshal(map[string]any{
						"type":         "done",
						"session_id":   chunk.SessionID,
						"input_tokens": chunk.InputTokens,
					})
				} else {
					payload, _ = json.Marshal(map[string]string{"type": "chunk", "text": chunk.Text})
				}
				fmt.Fprintf(w, "data: %s\n\n", payload)
				w.Flush()
				if chunk.Done || chunk.Error != nil {
					return
				}
			}
		}))
		return nil
	})

	// GET /api/tracks/:id/context-tokens — per-file token breakdown for the full inherited context.
	api.Get("/tracks/:id/context-tokens", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.GetContextTokensQuery, queries.GetContextTokensResult](
			c.Context(), qryBus, queries.GetContextTokensQuery{TrackID: c.Params("id")},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// GET /api/tracks/:id/sessions/:num/prompt-preview — builds the exact prompt
	// that would be sent to the LLM without actually calling it.
	api.Get("/tracks/:id/sessions/:num/prompt-preview", func(c *fiber.Ctx) error {
		num, err := strconv.Atoi(c.Params("num"))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid session number")
		}
		trackID := c.Params("id")

		cm, err := trackStore.GetConceptMap(c.Context(), trackID)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}

		// Shard-aware context loading — mirrors GenerateQuestionsHandler.run
		var contextFiles map[string]string
		var contextTokens int
		var shardID string
		meta, _ := trackStore.ReadSessionMetadata(c.Context(), trackID, num)
		if meta.ShardID != "" {
			shardID = meta.ShardID
			shardFiles, shardTok, serr := trackStore.LoadContextForShard(c.Context(), trackID, meta.ShardID)
			if serr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, serr.Error())
			}
			contextFiles = shardFiles
			contextTokens = shardTok
		} else {
			budget, berr := trackStore.LoadInheritedContext(c.Context(), trackID, cfg.ContextTokenLimit)
			if berr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, berr.Error())
			}
			contextFiles = budget.Files
			contextTokens = budget.TokensUsed
		}

		activeLevel := config.ActiveLevel()
		systemPrompt := commands.BuildSystemPrompt(activeLevel)
		userPrompt := commands.BuildUserPrompt(trackID, "preview", cm, contextFiles, activeLevel, 8)
		systemTokens := (len(systemPrompt) + 3) / 4
		userTokens := (len(userPrompt) + 3) / 4
		totalTokens := systemTokens + userTokens

		fileList := make([]string, 0, len(contextFiles))
		for name := range contextFiles {
			fileList = append(fileList, name)
		}

		// ── Context-management / resume awareness ────────────────────────────
		// call_mode: "fresh"    — no claude session ID stored; full context will be sent.
		// call_mode: "resumed"  — a claude --resume session ID exists; only the new
		//                         user prompt (delta) would be sent, saving context tokens.
		//
		// tokens_to_send: what the next LLM call would actually transmit.
		// tokens_saved:   tokens avoided by resume (0 when fresh).
		// accumulated_input_tokens: running total of tokens sent in prior LLM calls this session.
		callMode := "fresh"
		tokensToSend := totalTokens
		tokensSaved := 0
		if meta.ClaudeSessionID != "" {
			callMode = "resumed"
			tokensToSend = userTokens // only the new user message goes over the wire
			tokensSaved = systemTokens + contextTokens
		}

		return c.JSON(fiber.Map{
			"track_id":               trackID,
			"session_number":         num,
			"shard_id":               shardID,
			"call_mode":              callMode,
			"claude_session_id":      meta.ClaudeSessionID,
			"accumulated_input_tokens": meta.AccumulatedInputTokens,
			"tokens_to_send":         tokensToSend,
			"tokens_saved_by_resume": tokensSaved,
			"system_prompt":          systemPrompt,
			"user_prompt":            userPrompt,
			"system_prompt_tokens":   systemTokens,
			"user_prompt_tokens":     userTokens,
			"context_tokens":         contextTokens,
			"total_tokens":           totalTokens,
			"context_files_included": fileList,
			"soft_limit":             cfg.SoftTokenLimit,
			"hard_limit":             cfg.HardTokenLimit,
			"context_limit":          cfg.ContextTokenLimit,
		})
	})

	// ── Conversations ─────────────────────────────────────────────────────────

	// GET /api/conversations — list all conversations, newest first
	api.Get("/conversations", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.ListConversationsQuery, queries.ListConversationsResult](
			c.Context(), qryBus, queries.ListConversationsQuery{},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/conversations — create a new conversation
	// Body: { "track_ids": ["track_1", ...], "title": "optional" }
	api.Post("/conversations", func(c *fiber.Ctx) error {
		var body struct {
			TrackIDs []string `json:"track_ids"`
			Title    string   `json:"title"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		if len(body.TrackIDs) == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "track_ids required")
		}
		conv, err := convTurnHandler.Create(c.Context(), body.TrackIDs, body.Title)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusCreated).JSON(conv)
	})

	// GET /api/conversations/:id — get conversation + its index (if any)
	api.Get("/conversations/:id", func(c *fiber.Ctx) error {
		result, err := cqrs.Ask[queries.GetConversationQuery, queries.GetConversationResult](
			c.Context(), qryBus, queries.GetConversationQuery{ConversationID: c.Params("id")},
		)
		if err != nil {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return c.JSON(result)
	})

	// POST /api/conversations/:id/turn — SSE: one user turn, streams assistant reply
	// Body: { "message": "...", "adhoc_text": "..." }
	api.Post("/conversations/:id/turn", func(c *fiber.Ctx) error {
		var body struct {
			Message   string `json:"message"`
			AdHocText string `json:"adhoc_text"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		if strings.TrimSpace(body.Message) == "" {
			return fiber.NewError(fiber.StatusBadRequest, "message required")
		}
		cmd := commands.ConversationTurnCommand{
			ConversationID: c.Params("id"),
			UserMessage:    body.Message,
			AdHocText:      body.AdHocText,
		}
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			var conv domain.Conversation
			var turnErr error
			conv, turnErr = convTurnHandler.Stream(c.Context(), cmd, func(text string) {
				b, _ := json.Marshal(map[string]string{"type": "chunk", "text": text})
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.Flush()
			})
			if turnErr != nil {
				b, _ := json.Marshal(map[string]string{"type": "error", "message": turnErr.Error()})
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.Flush()
				return
			}
			// Send the last assistant message meta on Done.
			var meta *domain.ConversationMessageMeta
			for i := len(conv.Messages) - 1; i >= 0; i-- {
				if conv.Messages[i].Role == "assistant" {
					meta = conv.Messages[i].Meta
					break
				}
			}
			done := map[string]any{"type": "done"}
			if meta != nil {
				done["call_mode"] = meta.CallMode
				done["input_tokens"] = meta.InputTokensSent
				done["context_chunks"] = meta.ContextChunks
				done["claude_session_id"] = meta.ClaudeSessionID
			}
			b, _ := json.Marshal(done)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.Flush()
		}))
		return nil
	})

	// POST /api/conversations/:id/context — add track IDs to an existing conversation
	// Body: { "track_ids": ["track_2"] }
	api.Post("/conversations/:id/context", func(c *fiber.Ctx) error {
		var body struct {
			TrackIDs []string `json:"track_ids"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		conv, err := convTurnHandler.AddContext(c.Context(), c.Params("id"), body.TrackIDs)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(conv)
	})

	// GET /api/conversations/:id/index — get the structured index (or 404 if not indexed yet)
	api.Get("/conversations/:id/index", func(c *fiber.Ctx) error {
		idx, err := trackStore.ReadConversationIndex(c.Context(), c.Params("id"))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if idx.ConversationID == "" {
			return fiber.NewError(fiber.StatusNotFound, "not indexed yet — POST /index to generate")
		}
		return c.JSON(idx)
	})

	// POST /api/conversations/:id/index — SSE: generate structured index
	api.Post("/conversations/:id/index", func(c *fiber.Ctx) error {
		cmd := commands.IndexConversationCommand{ConversationID: c.Params("id")}
		c.Set("Content-Type", "text/event-stream")
		c.Set("Cache-Control", "no-cache")
		c.Set("Connection", "keep-alive")
		c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
			idx, err := indexConvHandler.Stream(c.Context(), cmd, func(text string) {
				b, _ := json.Marshal(map[string]string{"type": "chunk", "text": text})
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.Flush()
			})
			if err != nil {
				b, _ := json.Marshal(map[string]string{"type": "error", "message": err.Error()})
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.Flush()
				return
			}
			done := map[string]any{
				"type":         "done",
				"turn_count":   idx.TurnCount,
				"topics":       idx.Topics,
				"generation_id": idx.GenerationID,
			}
			b, _ := json.Marshal(done)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.Flush()
		}))
		return nil
	})

	// ── Platform routes — shell, auth, product federation ────────────────────
	// Spec: PLATFORM_DESIGN.md §3 (shell + lazy federation) and §4 (auth).
	shellDistDir := filepath.Join(cfg.ExperimentsDir, "shell", "frontend", "dist")
	shellIndex := shellDistDir + "/index.html"

	// Shell SPA — always pre-built, tiny (~10kb). Served for all /shell paths.
	app.Static("/shell", shellDistDir)
	app.Get("/shell", func(c *fiber.Ctx) error { return c.SendFile(shellIndex) })
	app.Get("/shell/*", func(c *fiber.Ctx) error { return c.SendFile(shellIndex) })

	// /api/auth/me — returns Claims for the current session.
	// Dev mode (DUMMY_ROLE_MODE=developer): returns admin claims without any token.
	app.Get("/api/auth/me", func(c *fiber.Ctx) error {
		if cfg.DummyRoleMode == "developer" {
			return c.JSON(core.DevClaims())
		}
		// TODO: validate HttpOnly JWT cookie → return real claims
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "not authenticated"})
	})

	// /api/auth/magic-link — stub: email flow not yet implemented
	app.Post("/api/auth/magic-link", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"error": "magic link email not yet implemented",
			"hint":  "set DUMMY_ROLE_MODE=developer to bypass auth in dev",
		})
	})

	// /launch/:token — validates magic link, sets JWT cookie, redirects to /shell.
	// Dev mode: any token (or none) redirects directly to /shell as admin.
	app.Get("/launch/:token", func(c *fiber.Ctx) error {
		if cfg.DummyRoleMode == "developer" {
			return c.Redirect("/shell", fiber.StatusFound)
		}
		// TODO: HMAC-verify token, lookup user, issue RS256 JWT cookie
		return c.Status(fiber.StatusNotImplemented).SendString("magic link validation not yet implemented")
	})

	// /assets/products/:product — serves lazy-loaded product JS bundles.
	// Shell's registry.ts references these as React.lazy(() => import('/assets/products/<name>.js')).
	app.Get("/assets/products/:product", core.ProductAssetHandler(cfg.ExperimentsDir))

	// ── SPA static serving (production) ──────────────────────────────────────
	// In dev: Vite dev server on :5173 proxies /api to here.
	// In prod: serve the built React app from web/dist/. All non-API routes
	// fall through to index.html so React Router handles client-side navigation.
	if cfg.DistDir != "" {
		app.Static("/", cfg.DistDir)
		app.Get("/*", func(c *fiber.Ctx) error {
			return c.SendFile(cfg.DistDir + "/index.html")
		})
	}

	return app
}

// commitDirect runs a best-effort git commit for fast synchronous handlers that write
// files outside the queue worker. Errors are logged but never returned to the caller —
// the HTTP response has already succeeded; the commit is durability, not correctness.
func sourceSet(hits []rag.Hit) map[string]bool {
	s := make(map[string]bool, len(hits))
	for _, h := range hits {
		s[h.Source] = true
	}
	return s
}

func setDiff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	return out
}

func commitDirect(git *queue.GitCommitter, files []string, op, label string) {
	msg := fmt.Sprintf("direct: %s %s", op, label)
	if _, err := git.Commit(files, msg); err != nil {
		log.Printf("server: git commit after %s %s: %v", op, label, err)
	}
}
