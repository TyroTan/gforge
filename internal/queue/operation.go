package queue

import "context"

// Operation identifies what a WorkItem does. Handlers are registered per-operation.
type Operation string

const (
	OpEvaluateResponses     Operation = "evaluate_responses"
	OpGenerateSynthesis     Operation = "generate_synthesis"
	OpApplySynthesis        Operation = "apply_synthesis"
	OpGitCommit             Operation = "git_commit"
	OpGenerateQuestions     Operation = "generate_questions"
	OpDistillThreads        Operation = "distill_threads"
	OpCompactFile           Operation = "compact_file"
	OpConversationTurnWrite    Operation = "conversation_turn_write"
	OpSummarize                Operation = "summarize"
	OpGitPush                  Operation = "git_push"
	OpSuggestPromotion         Operation = "suggest_promotion"
	OpGenerateQuestionsHorizon Operation = "generate_questions_horizon"
	OpExtractVocab             Operation = "extract_vocab"
)

// OpHandler executes a single WorkItem. A non-nil error triggers retry up to MaxAttempts.
type OpHandler interface {
	Handle(ctx context.Context, item WorkItem) error
}
