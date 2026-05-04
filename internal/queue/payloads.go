package queue

// Payload types — one per Operation. Callers JSON-encode these into EnqueueRequest.Payload.
// Server handlers in server/queue.go unmarshal WorkItem.Payload into the matching type.

type EvaluateResponsesPayload struct {
	TrackID       string `json:"track_id"`
	SessionNumber int    `json:"session_number"`
}

type GenerateSynthesisPayload struct {
	TrackID       string `json:"track_id"`
	SessionNumber int    `json:"session_number"`
}

type ApplySynthesisPayload struct {
	TrackID       string `json:"track_id"`
	SessionNumber int    `json:"session_number"`
}

type GenerateQuestionsPayload struct {
	TrackID       string `json:"track_id"`
	SessionNumber int    `json:"session_number"`
	LevelOverride string `json:"level_override,omitempty"` // e.g. "extreme", "intense"; empty = use env var
	OutputFile    string `json:"output_file,omitempty"`    // e.g. "01_questions_extreme.json"; empty = "01_questions.json"
}

// ExtractVocabPayload — reads all horizon question files + evaluations for the session,
// extracts vocabulary terms, and writes 05_vocab_terms.json.
type ExtractVocabPayload struct {
	TrackID       string `json:"track_id"`
	SessionNumber int    `json:"session_number"`
}

type DistillThreadsPayload struct {
	TrackID string `json:"track_id"`
}

type CompactFilePayload struct {
	TrackID  string `json:"track_id"`
	Filename string `json:"filename"`
}

// ConversationTurnWritePayload — queued (non-interactive) conversation turn.
type ConversationTurnWritePayload struct {
	ConversationID string `json:"conversation_id"`
	UserMessage    string `json:"user_message"`
	AdHocText      string `json:"ad_hoc_text,omitempty"`
}

// SummarizePayload — F9.3: ply-to-doc synthesis via LLM.
type SummarizePayload struct {
	Query         string `json:"query"`           // BM25 search query over ply records
	TargetSection string `json:"target_section"`  // exact markdown heading to update (e.g. "## 3. Sessions")
	TargetFile    string `json:"target_file"`     // filename relative to ExperimentsDir (default: "DESIGN.md")
	MaxRecords    int    `json:"max_records"`     // max ply hits to send to LLM (default: 8)
}

// GitCommitPayload — F7.4: git-commit-as-atomic-boundary.
type GitCommitPayload struct {
	TrackID string `json:"track_id"`
	Message string `json:"message"`
}

// GitPushPayload — F7.5: remote sync for DO.
type GitPushPayload struct {
	Remote string `json:"remote"`
	Branch string `json:"branch"`
}

// SuggestPromotionPayload — risk level promotion proposal for a feature.
// Created by intent_check.py when testability score ≤ 3; written to .proposals/.
type SuggestPromotionPayload struct {
	FeatureName      string `json:"feature_name"`
	CurrentRisk      string `json:"current_risk"`       // e.g. "low_risk"
	SuggestedRisk    string `json:"suggested_risk"`     // e.g. "medium_risk"
	TestabilityScore int    `json:"testability_score"`  // 0–4
	Reason           string `json:"reason"`
}
