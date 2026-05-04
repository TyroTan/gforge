import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '@/api/client'
import type { MetricsSnapshot, GetContextTokensResult, ListTracksResult, ServerConfig } from '@/api/types'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'

// ── helpers ───────────────────────────────────────────────────────────────────

function fmtTokens(n: number): string {
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

function fmtUptime(secs: number): string {
  if (secs < 60) return `${secs}s`
  if (secs < 3600) return `${Math.floor(secs / 60)}m ${secs % 60}s`
  const h = Math.floor(secs / 3600)
  const m = Math.floor((secs % 3600) / 60)
  return `${h}h ${m}m`
}

function pct(tokens: number, limit: number): number {
  return limit > 0 ? Math.min(100, (tokens / limit) * 100) : 0
}

function barColor(p: number): string {
  if (p >= 90) return 'bg-red-500'
  if (p >= 70) return 'bg-amber-500'
  return 'bg-emerald-500'
}

// ── API endpoint catalogue ───────────────────────────────────────────────────

interface EndpointDef {
  method: 'GET' | 'POST'
  path: string
  title: string
  desc: string
  group: 'monitoring' | 'data'
}

const API_ENDPOINTS: EndpointDef[] = [
  // ── Monitoring ──
  { group: 'monitoring', method: 'GET', path: '/api/config', title: 'Server Config', desc: 'Live token limits: context_token_limit, soft_token_limit, hard_token_limit.' },
  { group: 'monitoring', method: 'GET', path: '/api/metrics', title: 'System Metrics', desc: 'Uptime, per-event counts, recent event log (last 50).' },
  { group: 'monitoring', method: 'GET', path: '/api/tracks/:id/context-tokens', title: 'Context Token Breakdown', desc: 'Per-file token counts for the full inherited context, attributed to the source track in the ancestor chain. Sorted by size descending.' },
  { group: 'monitoring', method: 'GET', path: '/api/tracks/:id/sessions/:num/prompt-preview', title: 'Prompt Preview', desc: 'Exact system + user prompt that would be sent to the LLM — token estimates, call_mode (fresh/resumed), tokens_to_send, context files list.' },
  { group: 'monitoring', method: 'GET', path: '/api/tracks/:id/meta-synthesis/readiness', title: 'Meta-Synthesis Readiness', desc: 'Which approved shards are still missing evaluated sessions. ready=true when all shards are covered.' },
  { group: 'monitoring', method: 'GET', path: '/api/tracks/:id/sessions/:num/threads/:qid', title: 'Question Thread', desc: 'Full follow-up conversation history for one question — includes per-message meta: call_mode, input_tokens_sent, context_chunks_used, claude_session_id.' },
  { group: 'monitoring', method: 'GET', path: '/api/tracks/:id/sessions/:num/threads/:qid/preview', title: 'Thread Seed Preview', desc: 'Dry-run of the seed call for a question thread — shows call_mode, tokens_to_send, RAG chunks selected (file, heading, score, preview), system + user prompt, without calling the LLM.' },
  { group: 'monitoring', method: 'GET', path: '/api/ply/stats', title: 'Ply Session Stats', desc: 'Summary of captured Claude Code conversation history: total turns, sessions, role breakdown, sessions list with dates.' },
  { group: 'monitoring', method: 'POST', path: '/api/rag/compare', title: 'RAG Scorer Compare', desc: 'Side-by-side comparison of naive word-overlap vs BM25 vs BM25+PRF on the same query. Body: { query, k }. Returns hits + diff showing which sources each scorer found exclusively.' },
  { group: 'monitoring', method: 'POST', path: '/api/profile/distill', title: 'Profile Distill (raw)', desc: 'Run full distillation pipeline: signals → Haiku batch synthesis (20/call) → Sonnet reduce → profile_signals.md + profile.md. Body: { top_k, min_sessions, batch_size } (all optional). Use the Profile Signals panel above for interactive use.' },
  // ── Data ──
  { group: 'data', method: 'GET', path: '/api/tracks', title: 'List Tracks', desc: 'All tracks with parent/child tree, branch list, created_at. Includes is_composite and source_ids for merged tracks.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id', title: 'Get Track', desc: 'Track detail: concept map (all concepts + bloom levels) + session list. Includes composite provenance fields.' },
  { group: 'data', method: 'POST', path: '/api/tracks/merge', title: 'Merge Tracks', desc: 'Create a composite track from multiple source tracks. Body: { source_ids: string[], parent_id: string }. Returns new_track_id, file_count, total_concepts.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/context', title: 'Context Files', desc: 'All context files for a track (filename → raw content map).' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/split-plan', title: 'Split Plan', desc: 'Current shard split plan — null if corpus is within soft limit. Shows shard status, file assignments, token counts.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/meta-synthesis', title: 'Meta-Synthesis', desc: 'Track-level synthesis aggregated across all shard sessions. Null if not yet generated.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/sessions/:num/questions', title: 'Session Questions', desc: 'Generated questions for a session. Empty array if not yet generated.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/sessions/:num/responses', title: 'Session Responses', desc: 'Submitted responses for a session.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/sessions/:num/evaluations', title: 'Session Evaluations', desc: 'LLM evaluations per question — correctness, bloom level demonstrated, Brier score, calibration flag, feedback.' },
  { group: 'data', method: 'GET', path: '/api/tracks/:id/sessions/:num/synthesis', title: 'Session Synthesis', desc: 'Concept map update plan for a session — bloom advancement per concept, spaced repetition schedule.' },
  // ── Conversations ──
  { group: 'data', method: 'GET', path: '/api/conversations', title: 'List Conversations', desc: 'All conversations sorted newest first. Includes id, title, track_ids, message count, accumulated_input_tokens.' },
  { group: 'data', method: 'GET', path: '/api/conversations/:id', title: 'Get Conversation', desc: 'Full conversation transcript + index (if generated). Messages include per-turn meta: call_mode, input_tokens_sent, context_chunks_used, claude_session_id.' },
  { group: 'data', method: 'GET', path: '/api/conversations/:id/index', title: 'Conversation Index', desc: 'Structured index: summary, topics, key_decisions, open_questions, concept_indexes_referenced, per-ply breakdown. 404 if not yet indexed.' },
]

// ── sub-components ────────────────────────────────────────────────────────────

function MetricsPanel({ snapshot }: { snapshot: MetricsSnapshot }) {
  const counts = snapshot.counts ?? {}
  const countKeys = Object.keys(counts).sort()

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base flex items-center gap-2">
          System Metrics
          <Badge variant="outline" className="text-xs font-mono">{fmtUptime(snapshot.uptime_seconds)} uptime</Badge>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        {countKeys.length > 0 ? (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-muted-foreground text-xs uppercase border-b">
                <th className="text-left py-1 pr-4">Event</th>
                <th className="text-right py-1">Count</th>
              </tr>
            </thead>
            <tbody>
              {countKeys.map(k => (
                <tr key={k} className="border-b border-border/40 last:border-0">
                  <td className="py-1.5 pr-4 font-mono text-xs">{k}</td>
                  <td className="py-1.5 text-right tabular-nums">{counts[k]}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <p className="text-sm text-muted-foreground">No events recorded yet.</p>
        )}

        {snapshot.recent && snapshot.recent.length > 0 && (
          <div>
            <p className="text-xs text-muted-foreground uppercase tracking-wide mb-2">Recent events</p>
            <div className="space-y-1 max-h-64 overflow-y-auto">
              {snapshot.recent.map((ev, i) => (
                <div key={i} className="flex items-start gap-2 text-xs font-mono bg-muted/40 rounded px-2 py-1">
                  <span className="text-muted-foreground shrink-0">{new Date(ev.ts).toLocaleTimeString()}</span>
                  <span className="font-semibold shrink-0">{ev.event}</span>
                  {ev.track_id && <span className="text-muted-foreground">{ev.track_id}</span>}
                  {ev.tokens != null && ev.tokens > 0 && (
                    <span className="ml-auto shrink-0 text-primary">{fmtTokens(ev.tokens)} tok</span>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function ContextTokensPanel({
  tracks,
  config,
}: {
  tracks: ListTracksResult['tracks']
  config: ServerConfig | null
}) {
  const [selectedTrack, setSelectedTrack] = useState<string>(tracks[0]?.id ?? '')
  const [data, setData] = useState<GetContextTokensResult | null>(null)
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    if (!selectedTrack) return
    setLoading(true)
    setErr(null)
    api.getContextTokens(selectedTrack)
      .then(setData)
      .catch(e => setErr(String(e)))
      .finally(() => setLoading(false))
  }, [selectedTrack])

  const softLimit = config?.soft_token_limit ?? 250_000
  const contextLimit = config?.context_token_limit ?? 50_000

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base flex items-center gap-2">
          Context Token Breakdown
          {data && (
            <Badge variant="outline" className="text-xs font-mono">
              {fmtTokens(data.total_tokens)} total · {fmtTokens(contextLimit)} ctx limit · {fmtTokens(softLimit)} soft limit
            </Badge>
          )}
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex items-center gap-2">
          <label className="text-xs text-muted-foreground shrink-0">Track:</label>
          <select
            className="text-sm border rounded px-2 py-1 bg-background"
            value={selectedTrack}
            onChange={e => setSelectedTrack(e.target.value)}
          >
            {tracks.map(t => (
              <option key={t.id} value={t.id}>{t.id}</option>
            ))}
          </select>
          {data && (
            <span className="text-xs text-muted-foreground ml-auto">
              {data.file_count} files · {fmtTokens(data.total_tokens)} total tokens
            </span>
          )}
        </div>

        {loading && <p className="text-sm text-muted-foreground">Loading…</p>}
        {err && <p className="text-sm text-red-500">{err}</p>}

        {data && (
          <>
            {/* Total bar vs context_limit and soft_limit */}
            <div className="space-y-1">
              <div className="flex justify-between text-xs text-muted-foreground">
                <span>Context limit (per-session, inherited)</span>
                <span>{fmtTokens(data.total_tokens)} / {fmtTokens(contextLimit)}</span>
              </div>
              <div className="h-2 w-full rounded-full bg-muted overflow-hidden">
                <div
                  className={`h-full rounded-full transition-all ${barColor(pct(data.total_tokens, contextLimit))}`}
                  style={{ width: `${pct(data.total_tokens, contextLimit)}%` }}
                />
              </div>
              <div className="flex justify-between text-xs text-muted-foreground">
                <span>Split plan soft limit</span>
                <span>{fmtTokens(data.total_tokens)} / {fmtTokens(softLimit)}</span>
              </div>
              <div className="h-1.5 w-full rounded-full bg-muted overflow-hidden">
                <div
                  className={`h-full rounded-full transition-all ${barColor(pct(data.total_tokens, softLimit))}`}
                  style={{ width: `${pct(data.total_tokens, softLimit)}%` }}
                />
              </div>
            </div>

            <table className="w-full text-sm mt-1">
              <thead>
                <tr className="text-muted-foreground text-xs uppercase border-b">
                  <th className="text-left py-1 pr-2">File</th>
                  <th className="text-left py-1 pr-2">Source track</th>
                  <th className="text-right py-1 pr-2">Tokens</th>
                  <th className="text-right py-1">% of total</th>
                </tr>
              </thead>
              <tbody>
                {data.files.map(f => {
                  const share = data.total_tokens > 0 ? (f.tokens / data.total_tokens) * 100 : 0
                  return (
                    <tr key={f.filename} className="border-b border-border/40 last:border-0">
                      <td className="py-1.5 pr-2 font-mono text-xs max-w-[180px] truncate">{f.filename}</td>
                      <td className="py-1.5 pr-2 text-xs text-muted-foreground">{f.source_track_id}</td>
                      <td className="py-1.5 pr-2 text-right tabular-nums">{fmtTokens(f.tokens)}</td>
                      <td className="py-1.5 text-right">
                        <div className="flex items-center justify-end gap-1.5">
                          <div className="w-16 h-1.5 rounded-full bg-muted overflow-hidden">
                            <div
                              className="h-full rounded-full bg-primary/60"
                              style={{ width: `${share}%` }}
                            />
                          </div>
                          <span className="text-xs tabular-nums w-9 text-right">{share.toFixed(1)}%</span>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </>
        )}
      </CardContent>
    </Card>
  )
}

// ── JSON syntax highlighter ──────────────────────────────────────────────────

// Long string threshold — above this, render as an expandable block instead of inline.
const LONG_STRING = 80

function JsonNode({ value, depth }: { value: unknown; depth: number }) {
  const indent = '  '.repeat(depth)
  const innerIndent = '  '.repeat(depth + 1)

  if (value === null) return <span style={{ color: '#f87171' }}>null</span>
  if (typeof value === 'boolean') return <span style={{ color: '#c4b5fd' }}>{String(value)}</span>
  if (typeof value === 'number') return <span style={{ color: '#fcd34d' }}>{value}</span>

  if (typeof value === 'string') {
    const isLong = value.length > LONG_STRING || value.includes('\n')
    if (isLong) {
      return (
        <details style={{ display: 'inline-block', verticalAlign: 'top', maxWidth: '100%' }}>
          <summary style={{ color: '#86efac', cursor: 'pointer', listStyle: 'none', display: 'inline' }}>
            <span style={{ color: '#86efac' }}>"{value.slice(0, 60).replace(/\n/g, '↵')}{value.length > 60 ? '…' : ''}"</span>
            <span style={{ color: '#52525b', fontSize: '0.75em' }}> ({value.length} chars, click to expand)</span>
          </summary>
          <pre style={{
            marginTop: '4px',
            marginLeft: '8px',
            color: '#86efac',
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-word',
            borderLeft: '2px solid #166534',
            paddingLeft: '8px',
            maxWidth: '100%',
          }}>{value}</pre>
        </details>
      )
    }
    return <span style={{ color: '#86efac' }}>"{value}"</span>
  }

  if (Array.isArray(value)) {
    if (value.length === 0) return <span style={{ color: '#a1a1aa' }}>{'[]'}</span>
    return (
      <>
        {'[\n'}
        {value.map((item, i) => (
          <span key={i}>
            {innerIndent}<JsonNode value={item} depth={depth + 1} />{i < value.length - 1 ? ',' : ''}{'\n'}
          </span>
        ))}
        {indent}{']'}
      </>
    )
  }

  if (typeof value === 'object' && value !== null) {
    const entries = Object.entries(value as Record<string, unknown>)
    if (entries.length === 0) return <span style={{ color: '#a1a1aa' }}>{'{}'}</span>
    return (
      <>
        {'{\n'}
        {entries.map(([k, v], i) => (
          <span key={k}>
            {innerIndent}<span style={{ color: '#7dd3fc' }}>"{k}"</span>{': '}<JsonNode value={v} depth={depth + 1} />{i < entries.length - 1 ? ',' : ''}{'\n'}
          </span>
        ))}
        {indent}{'}'}
      </>
    )
  }

  return <span>{String(value)}</span>
}

function JSONView({ data }: { data: unknown }) {
  return (
    <pre className="text-xs font-mono bg-zinc-950 text-zinc-200 rounded p-3 overflow-auto max-h-[48rem] leading-relaxed">
      <JsonNode value={data} depth={0} />
    </pre>
  )
}

// ── single endpoint row ───────────────────────────────────────────────────────

function EndpointRow({ ep }: { ep: EndpointDef }) {
  // Extract path params: ":id", ":num", ":qid" → ["id", "num", "qid"]
  const paramNames = (ep.path.match(/:[a-z]+/g) ?? []).map(p => p.slice(1))

  const [open, setOpen] = useState(false)
  const [params, setParams] = useState<Record<string, string>>(
    Object.fromEntries(paramNames.map(p => [p, '']))
  )
  const [result, setResult] = useState<unknown>(null)
  const [status, setStatus] = useState<number | null>(null)
  const [elapsed, setElapsed] = useState<number | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function execute() {
    setLoading(true)
    setError(null)
    setResult(null)
    setStatus(null)
    setElapsed(null)

    // Build resolved URL
    let url = ep.path
    for (const [k, v] of Object.entries(params)) {
      url = url.replace(`:${k}`, encodeURIComponent(v || `<${k}>`))
    }

    const t0 = performance.now()
    try {
      const res = await fetch(url)
      const ms = Math.round(performance.now() - t0)
      setStatus(res.status)
      setElapsed(ms)
      const body = await res.json().catch(() => null)
      setResult(body)
    } catch (e) {
      setElapsed(Math.round(performance.now() - t0))
      setError(String(e))
    } finally {
      setLoading(false)
    }
  }

  const methodColor = ep.method === 'GET'
    ? 'border-emerald-500 text-emerald-600'
    : 'border-amber-500 text-amber-600'

  const resolvedPath = paramNames.reduce(
    (p, k) => p.replace(`:${k}`, params[k] || `:${k}`),
    ep.path,
  )

  return (
    <div className="border border-border/50 rounded-lg overflow-hidden">
      {/* Header row — always visible, click to expand */}
      <button
        className="w-full flex items-center gap-3 px-4 py-3 text-left hover:bg-muted/30 transition-colors"
        onClick={() => setOpen(o => !o)}
      >
        <Badge variant="outline" className={`text-[10px] font-mono shrink-0 ${methodColor}`}>
          {ep.method}
        </Badge>
        <code className="text-xs font-mono text-primary flex-1 truncate">{ep.path}</code>
        <span className="text-xs text-muted-foreground shrink-0">{ep.title}</span>
        <span className="text-muted-foreground text-xs shrink-0">{open ? '▲' : '▼'}</span>
      </button>

      {/* Expanded panel */}
      {open && (
        <div className="border-t border-border/40 px-4 py-3 space-y-3 bg-muted/10">
          <p className="text-xs text-muted-foreground">{ep.desc}</p>

          {/* Param inputs */}
          {paramNames.length > 0 && (
            <div className="flex flex-wrap gap-2 items-center">
              {paramNames.map(p => (
                <label key={p} className="flex items-center gap-1.5 text-xs">
                  <span className="text-muted-foreground font-mono">:{p}</span>
                  <input
                    type="text"
                    value={params[p]}
                    onChange={e => setParams(prev => ({ ...prev, [p]: e.target.value }))}
                    onKeyDown={e => e.key === 'Enter' && execute()}
                    placeholder={p}
                    className="border rounded px-2 py-1 text-xs font-mono bg-background w-32 focus:outline-none focus:ring-1 focus:ring-primary"
                  />
                </label>
              ))}
            </div>
          )}

          {/* Resolved URL + execute */}
          <div className="flex items-center gap-2 flex-wrap">
            <code className="text-[10px] font-mono text-muted-foreground bg-muted/40 px-2 py-1 rounded flex-1 truncate">
              {resolvedPath}
            </code>
            <button
              onClick={execute}
              disabled={loading}
              className="text-xs px-3 py-1.5 rounded bg-primary text-primary-foreground hover:bg-primary/90 disabled:opacity-50 font-medium shrink-0"
            >
              {loading ? 'Loading…' : 'Execute'}
            </button>
            {status != null && (
              <span className={`text-xs font-mono shrink-0 ${status < 300 ? 'text-emerald-500' : 'text-red-500'}`}>
                {status} · {elapsed}ms
              </span>
            )}
          </div>

          {/* Result */}
          {error && <p className="text-xs text-red-500">{error}</p>}
          {result != null && <JSONView data={result} />}
        </div>
      )}
    </div>
  )
}

// ── explorer ──────────────────────────────────────────────────────────────────

function EndpointGroup({ label, endpoints }: { label: string; endpoints: EndpointDef[] }) {
  return (
    <div className="space-y-2">
      <p className="text-xs font-semibold uppercase tracking-wider text-muted-foreground px-1">{label}</p>
      {endpoints.map(ep => (
        <EndpointRow key={ep.method + ep.path} ep={ep} />
      ))}
    </div>
  )
}

function APIExplorer() {
  const monitoring = API_ENDPOINTS.filter(ep => ep.group === 'monitoring')
  const data = API_ENDPOINTS.filter(ep => ep.group === 'data')
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">API Explorer</CardTitle>
      </CardHeader>
      <CardContent className="space-y-6">
        <EndpointGroup label="Monitoring" endpoints={monitoring} />
        <EndpointGroup label="Data" endpoints={data} />
      </CardContent>
    </Card>
  )
}

// ── profile signals panel ─────────────────────────────────────────────────────

interface ProfileSignal {
  term: string
  sessions: number
  return_to: number
  max_depth: number
  score: number
  snippets: string[]
}

interface ProfileSignalsData {
  signals: ProfileSignal[]
  total: number
  turns_searched: number
  sessions_searched: number
}

interface DistillResult {
  signals_extracted: number
  turns_searched: number
  sessions_searched: number
  batches_run: number
  profile_signals_path: string
  profile_path: string
}

function ProfileSignalsPanel() {
  const [topK, setTopK] = useState(60)
  const [minSessions, setMinSessions] = useState(1)
  const [data, setData] = useState<ProfileSignalsData | null>(null)
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [distilling, setDistilling] = useState(false)
  const [distillResult, setDistillResult] = useState<DistillResult | null>(null)
  const [distillErr, setDistillErr] = useState<string | null>(null)

  const fetchSignals = () => {
    setLoading(true)
    setErr(null)
    fetch(`/api/profile/signals?top_k=${topK}&min_sessions=${minSessions}`)
      .then(r => r.json())
      .then(setData)
      .catch(e => setErr(String(e)))
      .finally(() => setLoading(false))
  }

  useEffect(() => { fetchSignals() }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const distill = () => {
    setDistilling(true)
    setDistillErr(null)
    setDistillResult(null)
    fetch('/api/profile/distill', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ top_k: topK, min_sessions: minSessions }),
    })
      .then(r => r.json())
      .then(d => d.profile_path ? setDistillResult(d) : setDistillErr(d.message ?? JSON.stringify(d)))
      .catch(e => setDistillErr(String(e)))
      .finally(() => setDistilling(false))
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base flex items-center gap-2 flex-wrap">
          Profile Signals
          <code className="text-[10px] font-mono text-muted-foreground bg-muted/40 px-1.5 py-0.5 rounded">
            GET /api/profile/signals
          </code>
          {data && (
            <Badge variant="outline" className="text-xs font-mono">
              {data.total} signals · {data.turns_searched} turns · {data.sessions_searched} sessions
            </Badge>
          )}
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex items-center gap-3 flex-wrap">
          <label className="flex items-center gap-1.5 text-xs">
            <span className="text-muted-foreground">top_k</span>
            <input
              type="number" value={topK}
              onChange={e => setTopK(Number(e.target.value))}
              className="border rounded px-2 py-1 text-xs font-mono bg-background w-16 focus:outline-none focus:ring-1 focus:ring-primary"
            />
          </label>
          <label className="flex items-center gap-1.5 text-xs">
            <span className="text-muted-foreground">min_sessions</span>
            <input
              type="number" value={minSessions}
              onChange={e => setMinSessions(Number(e.target.value))}
              className="border rounded px-2 py-1 text-xs font-mono bg-background w-16 focus:outline-none focus:ring-1 focus:ring-primary"
            />
          </label>
          <button
            onClick={fetchSignals} disabled={loading}
            className="text-xs px-3 py-1.5 rounded border border-border hover:bg-muted/40 disabled:opacity-50"
          >
            {loading ? 'Loading…' : 'Refresh'}
          </button>
          <button
            onClick={distill} disabled={distilling}
            className="text-xs px-3 py-1.5 rounded bg-primary text-primary-foreground hover:bg-primary/90 disabled:opacity-50 font-medium ml-auto"
          >
            {distilling ? 'Distilling…' : 'Distill → profile.md'}
          </button>
        </div>

        {err && <p className="text-xs text-red-500">{err}</p>}

        {data && data.signals.length > 0 && (
          <div className="flex flex-wrap gap-1.5 pb-1">
            {data.signals.slice(0, 15).map(s => (
              <span
                key={s.term}
                title={`score ${s.score.toFixed(1)} · ${s.sessions} sessions · return-to ${s.return_to}`}
                className="text-[11px] font-mono px-2 py-0.5 rounded-full bg-primary/10 text-primary border border-primary/20"
              >
                {s.term}
              </span>
            ))}
          </div>
        )}

        {data && data.signals.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-xs">
              <thead>
                <tr className="text-muted-foreground text-[10px] uppercase border-b">
                  <th className="text-right py-1 pr-2 w-7">#</th>
                  <th className="text-left py-1 pr-3">Term</th>
                  <th className="text-right py-1 pr-2">Sessions</th>
                  <th className="text-right py-1 pr-2">Return-to</th>
                  <th className="text-right py-1 pr-2">Depth</th>
                  <th className="text-right py-1 pr-3">Score</th>
                  <th className="text-left py-1">Top snippet</th>
                </tr>
              </thead>
              <tbody>
                {data.signals.map((s, i) => (
                  <tr key={s.term} className="border-b border-border/30 last:border-0 hover:bg-muted/20 transition-colors">
                    <td className="py-1.5 pr-2 text-right text-muted-foreground tabular-nums">{i + 1}</td>
                    <td className="py-1.5 pr-3 font-mono text-primary">{s.term}</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums">{s.sessions}</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums">{s.return_to}</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums">{s.max_depth}</td>
                    <td className="py-1.5 pr-3 text-right tabular-nums font-medium">{s.score.toFixed(1)}</td>
                    <td className="py-1.5 max-w-[280px]">
                      {s.snippets?.[0]
                        ? <span className="text-muted-foreground truncate block" title={s.snippets[0]}>{s.snippets[0]}</span>
                        : <span className="text-muted-foreground/40">—</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {data && data.signals.length === 0 && (
          <p className="text-sm text-muted-foreground">No signals met min_sessions={minSessions} threshold.</p>
        )}

        {distillErr && <p className="text-xs text-red-500 mt-2">Distill error: {distillErr}</p>}
        {distillResult && (
          <div className="mt-2 p-3 rounded bg-emerald-950/30 border border-emerald-800/40 text-xs space-y-1">
            <p className="text-emerald-400 font-medium">Distillation complete</p>
            <p className="text-muted-foreground">
              {distillResult.signals_extracted} signals · {distillResult.batches_run} LLM batches · {distillResult.sessions_searched} sessions searched
            </p>
            <p className="font-mono text-emerald-300 truncate">{distillResult.profile_path}</p>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function TokenBudgetInfo({ config }: { config: ServerConfig | null }) {
  const fmt = (n: number | undefined) => n != null ? fmtTokens(n) : '…'
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Token Budget Reference</CardTitle>
      </CardHeader>
      <CardContent className="text-xs space-y-2 text-muted-foreground">
        <div className="grid grid-cols-2 gap-x-4 gap-y-1">
          <span className="font-medium text-foreground">Context limit (per session)</span>
          <span className="font-mono">{fmt(config?.context_token_limit)} tokens · AXON_CONTEXT_LIMIT</span>
          <span className="font-medium text-foreground">Soft limit (split plan trigger)</span>
          <span className="font-mono">{fmt(config?.soft_token_limit)} tokens · AXON_SOFT_LIMIT</span>
          <span className="font-medium text-foreground">Hard limit (abort)</span>
          <span className="font-mono">{fmt(config?.hard_token_limit)} tokens · AXON_HARD_LIMIT</span>
          <span className="font-medium text-foreground">Naive token estimate</span>
          <span className="font-mono">(len + 3) / 4  ≈ chars / 4</span>
        </div>
        <p className="pt-1">
          The three-zone model: <span className="text-foreground">0–250k</span> loads as-is,{' '}
          <span className="text-amber-500">250k–300k</span> triggers a split plan (HITL sharding),{' '}
          <span className="text-red-500">&gt;300k</span> hard-aborts. Compaction is optional noise reduction
          for individual verbose files — it never replaces splitting.
        </p>
        <p>
          <span className="text-foreground font-medium">Context compaction note:</span> manual compaction
          via the context editor writes <code>.compact.md</code> — it is not triggered automatically to
          avoid compaction loops. Each compaction call is one-shot and idempotent (hash-gated).
        </p>
        <p>
          <Link to="/" className="text-primary underline">
            View tracks →
          </Link>{' '}
          to open the context editor and inspect or compact individual files.
        </p>
      </CardContent>
    </Card>
  )
}

// ── page ──────────────────────────────────────────────────────────────────────

export function MonitoringPage() {
  const [snapshot, setSnapshot] = useState<MetricsSnapshot | null>(null)
  const [tracks, setTracks] = useState<ListTracksResult['tracks']>([])
  const [config, setConfig] = useState<ServerConfig | null>(null)
  const [loadErr, setLoadErr] = useState<string | null>(null)

  useEffect(() => {
    Promise.all([api.getMetrics(), api.listTracks(), api.getConfig()])
      .then(([m, t, c]) => {
        setSnapshot(m)
        setTracks(t.tracks ?? [])
        setConfig(c)
      })
      .catch(e => setLoadErr(String(e)))
  }, [])

  if (loadErr) {
    return (
      <div className="p-6 text-red-500 text-sm">Failed to load monitoring data: {loadErr}</div>
    )
  }

  return (
    <div className="p-6 max-w-4xl mx-auto space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">Monitoring</h1>
        <p className="text-sm text-muted-foreground mt-1">
          System metrics, token budgets, and API observability.
        </p>
      </div>

      <TokenBudgetInfo config={config} />

      {snapshot ? <MetricsPanel snapshot={snapshot} /> : (
        <Card><CardContent className="py-6 text-sm text-muted-foreground">Loading metrics…</CardContent></Card>
      )}

      {tracks.length > 0 ? (
        <ContextTokensPanel tracks={tracks} config={config} />
      ) : (
        <Card><CardContent className="py-6 text-sm text-muted-foreground">Loading tracks…</CardContent></Card>
      )}

      <ProfileSignalsPanel />

      <APIExplorer />
    </div>
  )
}
