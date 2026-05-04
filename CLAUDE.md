# Axon — Claude Code Project Index

> This file is auto-loaded by Claude Code at session start.
> Use the `query_axon_docs` MCP tool to fetch relevant sections before answering.
> Token budget: 2k–5k per call. See TOKEN_BUDGET.md for corpus split rules and tracking.

---

## How to use this project's docs

**Token consciousness:** Every query_axon_docs call costs ~2k–5k tokens of context. Call it only when the answer requires a doc lookup — not for every response. One call per response is almost always enough.

Before answering questions about rules, conventions, plans, or roadmap items,
call `query_axon_docs` with a relevant topic. Do not guess — look it up.

```
query_axon_docs("track naming convention")
query_axon_docs("fork vs clone difference")
query_axon_docs("sprint 1 items")
query_axon_docs("composite learner state")
query_axon_docs("gitignore rules sessions")
```

For **platform architecture, F9 pipeline, theory, or identity questions only**, use `query_platform_docs`:
```
query_platform_docs("platform auth magic link JWT")
query_platform_docs("BM25 compaction RAG upgrade")
query_platform_docs("shell lazy loading product federation")
query_platform_docs("generativity temporal definition axon persona")
query_platform_docs("what is axon strong signal convergence")
```

**Never call `query_ply_sessions`** unless `AXON_PLY_RETRIEVAL=1` is explicitly set — it loads hundreds of KB of raw session data. See TOKEN_BUDGET.md.

---

## Document Index

| File | Layer | What it governs |
|---|---|---|
| `DESIGN.md` | **How it's built + what it is** | Implemented architecture, invariants, data model, API surface, user stories, **learning theory grounding** (Bloom's extensions, calibration, dual state, prerequisite graph) |
| `plan.md` | v1 theory | v1 dimensions D1–D6, Bloom's distribution, spaced repetition schedule |
| `how_to.md` | Usage | Step-by-step: track creation, session workflow, fork/clone, naming conventions |
| `CHANGELOG.md` | History | Release history |
**Where constraints live:**
- Architectural invariants (code must always do X) → `DESIGN.md` §1
- Operational guardrails (Claude Code must never do X) → this file, below

**For identity and capability questions** ("what is axon", "does axon use X framework", "is this claim about axon accurate"):
→ consult `DESIGN.md` §2 (Core Concepts, including Bloom's extensions) and §8 (Theoretical Contributors coverage map).
Do not infer capability claims from the codebase alone — the learning theory grounding is documented in DESIGN.md, not derivable from Go files.

---

## Documentation sync (run after every code change)

DESIGN.md sections that describe implementation details carry `<!-- sources: file1, file2 -->` anchors. When you change a file, check whether any anchor references it and update that section if the content is now wrong.

**Mechanical checklist — before every commit:**

1. **Which files changed?** List them.
2. **CHANGELOG.md** — add an entry if the change is user-visible, architectural, or fixes a bug.
3. **DESIGN.md** — run: `grep -n "sources:.*<changed-filename>" DESIGN.md`. For each match, verify the described behavior still matches the code and update if not.
4. **If you wrote a new DESIGN.md section with implementation details** (function names, field lists, routes, step-by-step behavior): add `<!-- sources: path/to/file.go -->` immediately after the heading before committing.

**What does NOT need a doc sync check:**
- Changes to `track_*/` data files (sessions, context, concept maps) — these are learner data, not architecture
- Pure test files
- Comment-only changes

**Why this exists:** DESIGN.md has two kinds of content — stable philosophy (never goes stale) and volatile implementation facts (go stale immediately on refactor). Anchors mark the volatile sections so the staleness check is mechanical, not dependent on reasoning.

---

## Key guardrails (always apply)

- **Track data is VCS-tracked.** Sessions, contexts, conversations are committed. Never gitignore them.
- **Gitignored files: `metrics.jsonl` and `_pipeline_queue.jsonl` only.** Both are runtime state at `ExperimentsDir` root, not learner data. Nothing inside `track_*/` is ever gitignored.
- **Fork ≠ Clone.** Fork = child track (track_1_2), inherits parent. Clone = new root (track_2), no parent. Route: `POST /tracks/:id/fork` vs `POST /tracks`.
- **Active session data is immutable.** If a session has evaluations or synthesis, do not mutate its files.
- **Evidence state and exploration state never mix** in scoring logic (v2 dual state model).
- **Files starting with `_` are skipped** by the question generator (e.g. `_sources.md`).
- **Concept map inheritance is downstream-only, snapshot-based.** Fork/duplicate = point-in-time snapshot. The parent is effectively frozen for that lineage once LLM activity (question generation, evaluation, synthesis) has occurred on the child. If the parent needs to evolve, fork again — do not modify the parent in place. Do not propose upstream write-back, sibling cross-reading, or continuous sync. See `DESIGN.md` §2 "Concept Map Inheritance, Snapshots, and Learning Path Simulation".
- **Each fork is a learning path divergence, each merge is convergence.** The track tree simulates parallel learning trajectories from snapshot starting points. Do not propose patterns that couple paths laterally or require shared mutable state across branches.
- **Do not introduce foreign patterns.** Proposals that require bidirectional state, lateral coupling, or automatic propagation violate the core design. Raise the idea explicitly rather than implementing it.

---

## Architecture quick reference

```
axon/
  cmd/axon-mcp/     ← this MCP server (query_axon_docs tool)
  internal/
    rag/            ← BM25 + naive RAG, signal extraction, ply loader
    llm/claudecli/  ← Go wrapper around `claude` CLI binary
    commands/       ← all business logic (generate, evaluate, thread, distill, etc.)
    store/          ← filesystem-backed track/session store
  server/           ← Fiber HTTP API
  ui/               ← React frontend (axon product)
  products/
    ceo_group/
      shared_state.json         ← group-level JSON state (git-committed)
      ceo_for_tech/             ← exact axon copy, port 3457/5174
      ceo_for_non_tech/         ← non-tech vocabulary, port 3458/5175
  track_*/          ← VCS-tracked learning tracks
  prompts/          ← generic prompt templates (01–04)
```

---

## Platform — Active Sprint (update each sprint)

> **Source of truth:** `roadmap_v2.md` (axon epics) · `PLATFORM_DESIGN.md` (platform specs)
> This section is a quick-load signal so Claude Code knows where work is focused
> without needing an MCP query first.

**Current focus: v3 branch — F9.5 done — UI panels (QueuePanel + SignalsPanel in MonitoringPage.tsx) are next**

| Item | Epic | Status | Key file |
|---|---|---|---|
| CentralQueue goroutine + channel | F7.1 | ✅ Done | `internal/queue/central.go` |
| PipelineStore interface + JSONL impl | F7.2 | ✅ Done | `internal/queue/store_jsonl.go` |
| Worker: FuncHandler + payload types + HTTP endpoints | F7.3 | ✅ Done | `internal/queue/worker.go`, `server/queue.go` |
| Git-commit-as-atomic-boundary | F7.4 | ✅ Done | `internal/queue/git_ops.go` |
| Git worktree registry + multi-tenancy | F7.5 | ✅ Done | `internal/queue/worktree.go` |
| Ply capture hook + per-session JSONL | F9.0 | ✅ Done | `.claude/hooks/ply_capture.py` |
| PlyRecord loader + BM25 index + Search | F9.0 | ✅ Done | `internal/rag/ply.go`, `internal/rag/bm25.go` |
| MCP tool `query_ply_sessions` + `/api/ply/stats` | F9.0 | ✅ Done | `cmd/axon-mcp/main.go`, `server/server.go` |
| Divergence detection hook | F9.1 | ✅ Done | `.claude/hooks/divergence_check.py` |
| Retrieval frequency counter + promotion queue | F9.2 | ✅ Done | `internal/rag/hits.go`, `server/server.go` |
| OpSummarize: ply-to-doc synthesis | F9.3 | ✅ Done | `internal/commands/summarize.go`, `server/queue.go` |
| MCP tool `suggest_doc_update` | F9.4 | ✅ Done | `cmd/axon-mcp/suggest_doc.go` |
| MCP tool `capture_signal` (manual escape hatch) | F9.4 | ✅ Done | `cmd/axon-mcp/capture_signal.go` |
| MCP tool `classify_session` (Haiku on-demand) | F9.4 | ✅ Done | `cmd/axon-mcp/classify_session.go` |
| Stop hook autonomous classifier + notice banner | F9.5 | ✅ Done | `.claude/hooks/signal_classifier.py`, `signal_notice.py` |
| `GET /api/ply/signals` + dismiss endpoint | F9.5 | ✅ Done | `server/server.go` |
| UI: QueuePanel (Temporal-style) + SignalsPanel | F9.6 | **Next** | `ui/src/pages/MonitoringPage.tsx` |
| CoreDeps extraction | F5.1 | After F9 | `server/server.go` → `core/deps.go` |
| BM25 scorer + inverted index (product RAG) | F8.1 | After F5 | `core/rag/bm25/indexer.go` |

| Products scaffold (ceo_group) | v3 | ✅ Done | `products/ceo_group/` |

**Deferred (do not implement without explicit instruction):**
- F5 (multi-product router) — after F9 complete
- F8 (BM25 RAG for product layer) — after F5 complete; note F9 already ships BM25 for ply corpus
- Cross encoder re-ranker (F8.6) — add after BM25 measured in production
- Full platform router F5.2–F5.3 — build when second product has distinct logic
- ceo_for_non_tech term vocabulary changes — deferred until product flow finalized

---

## Spiral Alert Protocol

**Codename: `spiral`**

When you (the developer) say `spiral` or `spiral alert`, immediately:
1. Capture the signal to ASPIRATIONS.md under the right section (do not deliberate — write it)
2. Triage: blocker on current sprint? → address now. Design decision? → write to DESIGN.md/PLATFORM_DESIGN.md. Aspiration/concern? → ASPIRATIONS.md and continue.
3. Return a one-line verdict label
4. Resume the main path without further discussion unless the triage says otherwise

The signal is intentionally minimal. No description required. The compression is the point.

---

## Active tracks

| Track | Topic | Status |
|---|---|---|
| `track_1` | ML Fundamentals · ML Math Theory · RAG Architecture · LLM Systems · Pedagogy & Communication | clean slate root — no sessions, seed concept map |
| `track_2` | MLOps: Data Engineering · Model Lifecycle · Deployment & Serving · Monitoring & Reliability · MLOps Infrastructure | cold-start root — 20 scenario concept map, no sessions |

---

## MCP server notes

- Binary: `axon-mcp` (built from `cmd/axon-mcp/main.go`)
- **Two corpora:** `query_axon_docs` (design+roadmap, ~121 KB) · `query_platform_docs` (platform+theory, ~97 KB)
- **Ply retrieval gated:** `query_ply_sessions` disabled by default until F9.3 — set `AXON_PLY_RETRIEVAL=1` to enable
- **Budgets:** default 4 000 tok, hard max 5 000 tok per call
- Scorer: BM25 + PRF (internal/rag/bm25.go)
- Rebuild after changes: `go build -o axon-mcp ./cmd/axon-mcp/`
- Token usage logged to `ply_sessions/token_usage.jsonl` by `.claude/hooks/token_tracker.py`
- Full token budget rules: `TOKEN_BUDGET.md`
- This MCP config is project-scoped (`.mcp.json`) — does not affect other projects
