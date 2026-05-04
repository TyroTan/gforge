package rag

import "sort"

// Signal is a concept with demonstrated behavioral engagement across ply sessions.
// Unlike BM25 hits (textual salience), a signal measures cross-session recurrence,
// return-to behavior (leaving and coming back within a session), and thread depth.
type Signal struct {
	Term     string   `json:"term"`
	Sessions int      `json:"sessions"`  // distinct sessions containing this term
	ReturnTo int      `json:"return_to"` // sessions where term has non-adjacent mentions (gap > 2 turns)
	MaxDepth int      `json:"max_depth"` // longest consecutive-turn run mentioning this term
	Score    float64  `json:"score"`
	Snippets []string `json:"snippets"` // up to MaxSnippets supporting excerpts, highest TF first
}

// SignalOpts controls signal extraction behavior.
type SignalOpts struct {
	TopK        int     // default 60
	MinSessions int     // default 1
	MaxSnippets int     // default 3
	MaxTurnFrac float64 // default 0.20 — drop terms appearing in >20% of total turns (discourse noise)
}

// ExtractSignals derives behavioral signals from ply records.
// Pure function — zero LLM, zero IO, deterministic on the same input.
//
// Scoring: sessions×2 + returnTo×1.5 + maxDepth×0.5
// This weights breadth (cross-session reach) most, then durability (return-to),
// then depth (consecutive engagement). All three axes are required to rank highly.
func ExtractSignals(records []PlyRecord, opts SignalOpts) []Signal {
	if opts.TopK <= 0 {
		opts.TopK = 60
	}
	if opts.MinSessions <= 0 {
		opts.MinSessions = 1
	}
	if opts.MaxSnippets <= 0 {
		opts.MaxSnippets = 3
	}
	if opts.MaxTurnFrac <= 0 {
		opts.MaxTurnFrac = 0.20
	}

	// Group records into ordered per-session turn lists.
	type turn struct {
		terms   map[string]int
		content string
	}
	sessionTurns := map[string][]turn{}
	for _, r := range records {
		tf := tokenizeDoc(r.Content)
		sessionTurns[r.SessionID] = append(sessionTurns[r.SessionID], turn{tf, r.Content})
	}

	// Cross-session document frequency: how many distinct sessions contain each term.
	sessionDF := map[string]int{}
	for _, turns := range sessionTurns {
		seen := map[string]bool{}
		for _, t := range turns {
			for term := range t.terms {
				if !seen[term] {
					seen[term] = true
					sessionDF[term]++
				}
			}
		}
	}

	// Return-to: sessions where a term appears in turns with a gap > 2 between occurrences.
	// Counts once per session regardless of how many return-to gaps exist.
	returnTo := map[string]int{}
	for _, turns := range sessionTurns {
		termIdx := map[string][]int{}
		for i, t := range turns {
			for term := range t.terms {
				termIdx[term] = append(termIdx[term], i)
			}
		}
		for term, idxs := range termIdx {
			for j := 1; j < len(idxs); j++ {
				if idxs[j]-idxs[j-1] > 2 {
					returnTo[term]++
					break
				}
			}
		}
	}

	// MaxDepth: longest consecutive-turn run containing a term across all sessions.
	maxDepth := map[string]int{}
	for _, turns := range sessionTurns {
		termIdx := map[string][]int{}
		for i, t := range turns {
			for term := range t.terms {
				termIdx[term] = append(termIdx[term], i)
			}
		}
		for term, idxs := range termIdx {
			run, best := 1, 1
			for j := 1; j < len(idxs); j++ {
				if idxs[j] == idxs[j-1]+1 {
					run++
					if run > best {
						best = run
					}
				} else {
					run = 1
				}
			}
			if best > maxDepth[term] {
				maxDepth[term] = best
			}
		}
	}

	// Snippets: top-MaxSnippets turns by per-turn TF for each term.
	type candidate struct {
		tf      int
		content string
	}
	termCandidates := map[string][]candidate{}
	for _, turns := range sessionTurns {
		for _, t := range turns {
			for term, tf := range t.terms {
				termCandidates[term] = append(termCandidates[term], candidate{tf, t.content})
			}
		}
	}
	snippets := map[string][]string{}
	for term, cands := range termCandidates {
		sort.Slice(cands, func(i, j int) bool { return cands[i].tf > cands[j].tf })
		var snips []string
		for i := 0; i < opts.MaxSnippets && i < len(cands); i++ {
			c := cands[i].content
			if len(c) > 220 {
				c = c[:220] + "…"
			}
			snips = append(snips, c)
		}
		snippets[term] = snips
	}

	// Total turn count for the turn-frequency cap.
	totalTurns := len(records)

	// Per-term total turn frequency (across all sessions, not distinct).
	termTurnCount := map[string]int{}
	for _, turns := range sessionTurns {
		for _, t := range turns {
			for term := range t.terms {
				termTurnCount[term]++
			}
		}
	}

	// Rank and filter.
	type kv struct {
		term  string
		score float64
	}
	ranked := make([]kv, 0, len(sessionDF))
	for term, sc := range sessionDF {
		if sc < opts.MinSessions {
			continue
		}
		if totalTurns > 0 && float64(termTurnCount[term])/float64(totalTurns) > opts.MaxTurnFrac {
			continue // discourse noise — too common across turns
		}
		score := float64(sc)*2.0 + float64(returnTo[term])*1.5 + float64(maxDepth[term])*0.5
		ranked = append(ranked, kv{term, score})
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	if len(ranked) > opts.TopK {
		ranked = ranked[:opts.TopK]
	}

	out := make([]Signal, len(ranked))
	for i, kv := range ranked {
		out[i] = Signal{
			Term:     kv.term,
			Sessions: sessionDF[kv.term],
			ReturnTo: returnTo[kv.term],
			MaxDepth: maxDepth[kv.term],
			Score:    kv.score,
			Snippets: snippets[kv.term],
		}
	}
	return out
}
