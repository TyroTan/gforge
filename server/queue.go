package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/tyrohunt/axon/internal/commands"
	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/queue"
	"github.com/tyrohunt/axon/internal/store/filesystem"
)

// queueDeps holds command handlers needed to back the queue's OpHandlers.
type queueDeps struct {
	store                    *filesystem.TrackStore
	gitCommitter             *queue.GitCommitter
	experimentsDir           string
	evaluateResponsesHandler *commands.EvaluateResponsesHandler
	generateSynthesisHandler *commands.GenerateSynthesisHandler
	applySynthesisHandler    *commands.ApplySynthesisHandler
	generateQuestionsHandler *commands.GenerateQuestionsHandler
	distillThreadsHandler    *commands.DistillThreadsHandler
	compactFileHandler       *commands.CompactFileHandler
	summarizeHandler         *commands.SummarizeHandler
	extractVocabHandler      *commands.ExtractVocabHandler
	centralQueue             *queue.CentralQueue
}

// registerQueueHandlers wires all ten OpHandlers onto q.
// Six ops are live; four are stubs pending later sprints:
//   - OpConversationTurnWrite: interactive streaming — needs design decision
//   - OpSummarize:             no command exists yet
//   - OpGitCommit:             F7.4
//   - OpGitPush:               F7.5
func registerQueueHandlers(q *queue.CentralQueue, deps queueDeps) {
	q.Register(queue.OpEvaluateResponses, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.EvaluateResponsesPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("evaluate_responses: bad payload: %w", err)
		}
		return drainStream(deps.evaluateResponsesHandler.Stream(ctx, commands.EvaluateResponsesCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
		}))
	}))

	q.Register(queue.OpGenerateSynthesis, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.GenerateSynthesisPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("generate_synthesis: bad payload: %w", err)
		}
		return drainStream(deps.generateSynthesisHandler.Stream(ctx, commands.GenerateSynthesisCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
		}))
	}))

	q.Register(queue.OpApplySynthesis, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.ApplySynthesisPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("apply_synthesis: bad payload: %w", err)
		}
		return deps.applySynthesisHandler.Handle(ctx, commands.ApplySynthesisCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
		})
	}))

	q.Register(queue.OpGenerateQuestions, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.GenerateQuestionsPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("generate_questions: bad payload: %w", err)
		}
		return drainStream(deps.generateQuestionsHandler.Stream(ctx, commands.GenerateQuestionsCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
			LevelOverride: p.LevelOverride,
			OutputFile:    p.OutputFile,
		}))
	}))

	// horizonChain defines the ordered sequence of levels and their output files.
	// Each step enqueues the next on completion; the terminal step enqueues OpExtractVocab.
	type horizonStep struct {
		nextLevel string
		nextFile  string
		terminal  bool // if true, enqueue OpExtractVocab after this step
	}
	horizonChain := map[string]horizonStep{
		"extreme": {nextLevel: "intense", nextFile: "01_questions_intense.json"},
		"intense": {nextLevel: "", nextFile: "01_questions.json"},
		"":        {terminal: true},
	}

	q.Register(queue.OpGenerateQuestionsHorizon, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.GenerateQuestionsPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("generate_questions_horizon: bad payload: %w", err)
		}
		if err := drainStream(deps.generateQuestionsHandler.Stream(ctx, commands.GenerateQuestionsCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
			LevelOverride: p.LevelOverride,
			OutputFile:    p.OutputFile,
		})); err != nil {
			return err
		}

		step, ok := horizonChain[p.LevelOverride]
		if !ok {
			return fmt.Errorf("generate_questions_horizon: unknown level %q", p.LevelOverride)
		}

		var nextOp queue.Operation
		var nextPayload interface{}
		if step.terminal {
			nextOp = queue.OpExtractVocab
			nextPayload = queue.ExtractVocabPayload{TrackID: p.TrackID, SessionNumber: p.SessionNumber}
		} else {
			nextOp = queue.OpGenerateQuestionsHorizon
			nextPayload = queue.GenerateQuestionsPayload{
				TrackID:       p.TrackID,
				SessionNumber: p.SessionNumber,
				LevelOverride: step.nextLevel,
				OutputFile:    step.nextFile,
			}
		}

		b, err := json.Marshal(nextPayload)
		if err != nil {
			return fmt.Errorf("generate_questions_horizon: marshal next payload: %w", err)
		}
		key := fmt.Sprintf("horizon-%s-%s-%d", nextOp, p.TrackID, p.SessionNumber)
		_, err = deps.centralQueue.Enqueue(ctx, queue.EnqueueRequest{
			IdempotencyKey: key,
			Operation:      nextOp,
			Payload:        json.RawMessage(b),
		})
		return err
	}))

	q.Register(queue.OpExtractVocab, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.ExtractVocabPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("extract_vocab: bad payload: %w", err)
		}
		return deps.extractVocabHandler.Handle(ctx, commands.ExtractVocabCommand{
			TrackID:       p.TrackID,
			SessionNumber: p.SessionNumber,
		})
	}))

	q.Register(queue.OpDistillThreads, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.DistillThreadsPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("distill_threads: bad payload: %w", err)
		}
		_, err := deps.distillThreadsHandler.RunSilent(ctx, commands.DistillThreadsCommand{TrackID: p.TrackID})
		return err
	}))

	q.Register(queue.OpCompactFile, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.CompactFilePayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("compact_file: bad payload: %w", err)
		}
		return drainStream(deps.compactFileHandler.Stream(ctx, commands.CompactFileCommand{
			TrackID:  p.TrackID,
			Filename: p.Filename,
		}))
	}))

	q.Register(queue.OpGitCommit, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.GitCommitPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("git_commit: bad payload: %w", err)
		}
		msg := p.Message
		if msg == "" {
			msg = queue.CommitMessage(queue.OpGitCommit, item.ID)
		}
		// AffectsFiles drives git add; payload.Message overrides the commit message.
		// The auto-commit in process() is skipped for OpGitCommit (AffectsFiles empty by convention).
		_, err := deps.gitCommitter.Commit(item.AffectsFiles, msg)
		return err
	}))

	stub := func(name string) queue.OpHandler {
		return queue.HandlerFunc(func(_ context.Context, _ queue.WorkItem) error {
			return fmt.Errorf("%s: not yet implemented", name)
		})
	}
	q.Register(queue.OpConversationTurnWrite, stub("conversation_turn_write"))
	q.Register(queue.OpSummarize, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.SummarizePayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("summarize: bad payload: %w", err)
		}
		_, err := deps.summarizeHandler.Run(ctx, commands.SummarizeCommand{
			ExperimentsDir: deps.experimentsDir,
			ItemID:         item.ID,
			Query:          p.Query,
			TargetSection:  p.TargetSection,
			TargetFile:     p.TargetFile,
			MaxRecords:     p.MaxRecords,
		})
		return err
	}))
	q.Register(queue.OpGitPush, stub("git_push")) // F7.5
	q.Register(queue.OpSuggestPromotion, queue.HandlerFunc(func(ctx context.Context, item queue.WorkItem) error {
		var p queue.SuggestPromotionPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return fmt.Errorf("suggest_promotion: bad payload: %w", err)
		}
		return writeSuggestPromotionProposal(deps.experimentsDir, item.ID, p)
	}))
}

// registerQueueRoutes adds queue HTTP endpoints to the given router group.
//
//	POST /queue                 — enqueue an operation
//	GET  /queue/:id             — get entry by ID
//	GET  /queue?status=<status> — list entries by status (default: pending)
func registerQueueRoutes(api fiber.Router, q *queue.CentralQueue, store queue.PipelineStore, roleMode string) {
	queueRouter := api.Group("/queue", func(c *fiber.Ctx) error {
		if roleMode != "developer" {
			return fiber.NewError(fiber.StatusForbidden, "queue requires DUMMY_ROLE_MODE=developer")
		}
		return c.Next()
	})

	queueRouter.Post("", func(c *fiber.Ctx) error {
		var body struct {
			Operation      queue.Operation `json:"operation"`
			Payload        json.RawMessage `json:"payload"`
			IdempotencyKey string          `json:"idempotency_key"`
			UserID         string          `json:"user_id"`
			BranchName     string          `json:"branch_name"`
			AffectsFiles   []string        `json:"affects_files"`
			Priority       int             `json:"priority"`
		}
		if err := c.BodyParser(&body); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
		}
		if body.Operation == "" {
			return fiber.NewError(fiber.StatusBadRequest, "operation is required")
		}
		if body.IdempotencyKey == "" {
			return fiber.NewError(fiber.StatusBadRequest, "idempotency_key is required")
		}
		res, err := q.Enqueue(c.Context(), queue.EnqueueRequest{
			IdempotencyKey: body.IdempotencyKey,
			UserID:         body.UserID,
			BranchName:     body.BranchName,
			Operation:      body.Operation,
			Payload:        body.Payload,
			AffectsFiles:   body.AffectsFiles,
			Priority:       body.Priority,
		})
		if err != nil {
			if errors.Is(err, queue.ErrMaxTenantsExceeded) {
				return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusAccepted).JSON(res)
	})

	// GET /api/queue/stats — registered before /:id so "stats" is not captured as a param
	queueRouter.Get("/stats", func(c *fiber.Ctx) error {
		stats, err := store.Stats(c.Context())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(stats)
	})

	queueRouter.Get("/:id", func(c *fiber.Ctx) error {
		entry, err := store.FindByID(c.Context(), c.Params("id"))
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				return fiber.NewError(fiber.StatusNotFound, "entry not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(entry)
	})

	// GET /api/queue?status=<s>&user_id=<u>&operation=<op>
	// Any combination of filters; all optional. Defaults to status=pending when none given.
	queueRouter.Get("", func(c *fiber.Ctx) error {
		f := queue.EntryFilter{
			Status:    queue.EntryStatus(c.Query("status")),
			UserID:    c.Query("user_id"),
			Operation: queue.Operation(c.Query("operation")),
		}
		if f.Status == "" && f.UserID == "" && f.Operation == "" {
			f.Status = queue.StatusPending
		}
		entries, err := store.ListByFilter(c.Context(), f)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(entries)
	})
}

// ── helpers ──────────────────────────────────────────────────────────────────

// writeSuggestPromotionProposal writes a risk-promotion proposal file to ply_sessions/.proposals/.
// No LLM call — purely a structured notice for developer review.
func writeSuggestPromotionProposal(experimentsDir, itemID string, p queue.SuggestPromotionPayload) error {
	proposalsDir := filepath.Join(experimentsDir, "ply_sessions", ".proposals")
	if err := os.MkdirAll(proposalsDir, 0755); err != nil {
		return fmt.Errorf("suggest_promotion: mkdir: %w", err)
	}
	id := itemID + "_suggest-promotion_" + strings.ToLower(strings.ReplaceAll(p.FeatureName, " ", "-"))
	outPath := filepath.Join(proposalsDir, id+".md")
	if _, err := os.Stat(outPath); err == nil {
		return nil // already written; idempotent
	}
	content := fmt.Sprintf(`---
id: %s
feature: %s
current_risk: %s
suggested_risk: %s
testability_score: %d
generated_at: %s
---

## Risk Promotion Proposal: %s

**Testability score:** %d/4 (threshold ≤ 3 triggers this proposal)

**Reason:** %s

**Action required:** Review and explicitly set risk_level in _feature_map.json.
Approval required before treating this feature as %s.
`, id, p.FeatureName, p.CurrentRisk, p.SuggestedRisk, p.TestabilityScore,
		time.Now().UTC().Format(time.RFC3339),
		p.FeatureName, p.TestabilityScore, p.Reason, p.SuggestedRisk)
	return os.WriteFile(outPath, []byte(content), 0644)
}

// drainStream consumes a Chunk channel synchronously, returning the first error.
func drainStream(ch <-chan llm.Chunk) error {
	for chunk := range ch {
		if chunk.Error != nil {
			return chunk.Error
		}
		if chunk.Done {
			return nil
		}
	}
	return nil
}
