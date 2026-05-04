# Axon V3 — Product Index

Product ID:  `axon_v3`
Group:       `axon_group`
Ports:       backend :3459 (standalone) · frontend dev :5177

## How to use this product

**Standalone dev (correct for actual session work):**
```bash
# Terminal 1 — backend
cd products/axon_group/axon_v3
AXON_DIR=$(pwd) PORT=3459 go run .

# Terminal 2 — frontend dev server (proxies /api → :3459)
cd products/axon_group/axon_v3/frontend
npm run dev
# then open http://localhost:5177
```

`./dev.sh` builds the lib bundle (for shell federation) and starts the backend — it does **not** serve a UI page from :3459. Use the Vite dev server at :5177 for actual UI work.

Track data lives at `products/axon_group/axon_v3/track_*/`. Only tracks inside this directory are visible when running standalone.

**Through shell (:3456):** Shell lazy-loads `axon_v3.js` correctly, but API calls (`BASE = '/api'`) go to the shell's origin (root axon backend) → shows root axon's tracks (track_1–track_5), not axon_v3's tracks. This is the F5 gap. Do not use shell mode for actual session work until F5 is built.

## Track Store

| Track | Purpose | Status |
|---|---|---|
| `track_6/` | Attorney JD prep — Local LLM, AnythingLLM, Legal RAG | Active |

## Architecture

Backend: `server/server.go` delegates to the root axon server package. `ExperimentsDir` = this product directory (set by `dev.sh` via `AXON_DIR=$SCRIPT_DIR`). The track store scans this directory for `track_*/` subdirectories.

Frontend: `frontend/` — lib-mode Vite build → `dist/axon_v3.js`. Lazy-loaded by the shell federation layer. API calls use `BASE = '/api'` (relative) — points to whichever backend serves the page origin.

**New fields in axon_v3 (not in root axon):**
- `Response.surprise_tag` — learner marks unmet prerequisite (UI checkbox)
- `Response.learner_inquiry` — question left after answering
- `Response.learner_association` — concept the learner thinks is related
- `Evaluation.surprise_tagged` — propagated from Response.surprise_tag into 03_evaluations.json
- `Evaluation.prerequisite_gap` — LLM-named specific concept the learner needs before re-attempting

To diverge further: copy relevant handlers into `server/` and stop delegating.
