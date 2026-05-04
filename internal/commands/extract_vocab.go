package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tyrohunt/axon/internal/domain"
	"github.com/tyrohunt/axon/internal/llm"
	"github.com/tyrohunt/axon/internal/store/filesystem"
)

const vocabModel = "claude-haiku-4-5-20251001"
const vocabMaxTokens = 2048

type ExtractVocabCommand struct {
	TrackID       string
	SessionNumber int
}

type ExtractVocabHandler struct {
	store  *filesystem.TrackStore
	client llm.Client
}

func NewExtractVocabHandler(store *filesystem.TrackStore, client llm.Client) *ExtractVocabHandler {
	return &ExtractVocabHandler{store: store, client: client}
}

func (h *ExtractVocabHandler) Handle(ctx context.Context, cmd ExtractVocabCommand) error {
	if existing, _ := h.store.ReadSessionFile(ctx, cmd.TrackID, cmd.SessionNumber, "05_vocab_terms.json"); len(existing) > 0 {
		return nil
	}

	var allQuestions strings.Builder
	for _, fname := range []string{"01_questions_extreme.json", "01_questions_intense.json", "01_questions.json"} {
		data, _ := h.store.ReadSessionFile(ctx, cmd.TrackID, cmd.SessionNumber, fname)
		if len(data) > 0 {
			fmt.Fprintf(&allQuestions, "\n## %s\n%s\n", fname, string(data))
		}
	}
	if allQuestions.Len() == 0 {
		return fmt.Errorf("extract_vocab: no question files found for track %s session %d", cmd.TrackID, cmd.SessionNumber)
	}

	var evalSection string
	if evalData, _ := h.store.ReadSessionFile(ctx, cmd.TrackID, cmd.SessionNumber, "03_evaluations.json"); len(evalData) > 0 {
		evalSection = fmt.Sprintf("\n## 03_evaluations.json\n%s\n", string(evalData))
	}

	system := `You are a vocabulary extraction assistant for the Axon learning system.

Given session questions and optional evaluations, extract domain terms the learner needs as prerequisite vocabulary.
Focus on: technical jargon, acronyms, product names, protocol names, domain-specific concepts that appear in questions or choices but whose definition is assumed rather than taught.

Output ONLY a JSON array. No prose, no markdown fences.
Each object:
{
  "term": "<exact term as it appears>",
  "definition": "<1-sentence plain-language definition>",
  "source_question_ids": ["q_1", "q_3"],
  "source": "question|choices|evaluator_notes",
  "bloom_target": 1
}

Rules:
- bloom_target is always 1 (vocabulary recall)
- Deduplicate: if a term appears in multiple questions, merge into one entry with all source_question_ids
- Skip terms already defined within the question text itself
- Maximum 15 terms; prefer the most test-relevant ones if more are found
- If no vocabulary terms are needed, output: []`

	user := fmt.Sprintf("Session data for track %s, session %d:\n%s%s\nExtract vocabulary terms.",
		cmd.TrackID, cmd.SessionNumber, allQuestions.String(), evalSection)

	chunks := h.client.Stream(ctx, vocabModel, system, []llm.Message{{Role: "user", Content: user}}, vocabMaxTokens)
	var sb strings.Builder
	for chunk := range chunks {
		if chunk.Error != nil {
			return fmt.Errorf("extract_vocab: llm: %w", chunk.Error)
		}
		if chunk.Text != "" {
			sb.WriteString(chunk.Text)
		}
		if chunk.Done {
			break
		}
	}

	raw := strings.TrimSpace(sb.String())
	if strings.HasPrefix(raw, "```") {
		if idx := strings.Index(raw, "\n"); idx >= 0 {
			raw = raw[idx+1:]
		}
		if idx := strings.LastIndex(raw, "```"); idx >= 0 {
			raw = raw[:idx]
		}
		raw = strings.TrimSpace(raw)
	}

	var terms []domain.VocabTerm
	if err := json.Unmarshal([]byte(raw), &terms); err != nil {
		return fmt.Errorf("extract_vocab: parse JSON: %w (raw prefix: %.200s)", err, raw)
	}

	b, err := json.MarshalIndent(terms, "", "  ")
	if err != nil {
		return fmt.Errorf("extract_vocab: marshal: %w", err)
	}
	return h.store.WriteSessionFile(ctx, cmd.TrackID, cmd.SessionNumber, "05_vocab_terms.json", b)
}
