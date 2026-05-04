// Package rag provides a naive, deterministic retrieval layer.
// No embeddings — uses markdown-heading-based chunking and word-overlap scoring.
// Designed for structured course-material markdown files.
package rag

import (
	"sort"
	"strings"
)

// Chunk is one retrievable section of a context file.
type Chunk struct {
	File    string  // source filename
	Heading string  // nearest markdown heading (# / ## / ###), or ""
	Content string  // raw text of this section
	Tokens  int     // naive token estimate: (len+3)/4
	Score   float64 // relevance score vs query (set by TopK)
}

// ChunkFiles splits context files into chunks by markdown headings.
// Each file is split at heading boundaries (lines starting with #).
// Chunks that exceed maxChunkTokens are further split by double-newline paragraphs
// so individual chunks stay manageable.
func ChunkFiles(files map[string]string, maxChunkTokens int) []Chunk {
	var chunks []Chunk
	for filename, content := range files {
		if strings.HasPrefix(filename, "_") {
			continue // skip _sources.md, _split_plan.md etc.
		}
		chunks = append(chunks, splitFile(filename, content, maxChunkTokens)...)
	}
	return chunks
}

// MinScore is the minimum relevance score a chunk must reach to be included
// in TopK results. Chunks scoring below this threshold are discarded as
// off-topic. Set to 0 to disable filtering.
const MinScore = 0.30

// TopK ranks chunks by relevance to query and returns the highest-scoring
// chunks that fit within tokenLimit total tokens.
// k is an upper bound on the number of chunks returned.
// Chunks with Score < MinScore are excluded.
func TopK(chunks []Chunk, query string, k, tokenLimit int) []Chunk {
	queryWords := tokenizeQuery(query)
	if len(queryWords) == 0 {
		// No query signal — return first-fit chunks up to limit.
		return budgetFill(chunks, k, tokenLimit)
	}

	scored := make([]Chunk, 0, len(chunks))
	for _, c := range chunks {
		c.Score = score(c.Content+" "+c.Heading, queryWords)
		if c.Score >= MinScore {
			scored = append(scored, c)
		}
	}
	sort.Slice(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	return budgetFill(scored, k, tokenLimit)
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func splitFile(filename, content string, maxChunkTokens int) []Chunk {
	lines := strings.Split(content, "\n")
	var chunks []Chunk
	var curHeading string
	var curLines []string

	flush := func() {
		if len(curLines) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(curLines, "\n"))
		if text == "" {
			return
		}
		// If this section is too big, split by paragraphs.
		if (len(text)+3)/4 > maxChunkTokens {
			for _, para := range splitParagraphs(text, maxChunkTokens) {
				chunks = append(chunks, Chunk{
					File:    filename,
					Heading: curHeading,
					Content: para,
					Tokens:  (len(para) + 3) / 4,
				})
			}
		} else {
			chunks = append(chunks, Chunk{
				File:    filename,
				Heading: curHeading,
				Content: text,
				Tokens:  (len(text) + 3) / 4,
			})
		}
		curLines = nil
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "#") {
			flush()
			curHeading = strings.TrimLeft(line, "#")
			curHeading = strings.TrimSpace(curHeading)
		} else {
			curLines = append(curLines, line)
		}
	}
	flush()
	return chunks
}

func splitParagraphs(text string, maxChunkTokens int) []string {
	paras := strings.Split(text, "\n\n")
	var result []string
	var buf []string
	bufTok := 0

	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		ptok := (len(p) + 3) / 4
		if bufTok+ptok > maxChunkTokens && len(buf) > 0 {
			result = append(result, strings.Join(buf, "\n\n"))
			buf = nil
			bufTok = 0
		}
		buf = append(buf, p)
		bufTok += ptok
	}
	if len(buf) > 0 {
		result = append(result, strings.Join(buf, "\n\n"))
	}
	return result
}

var stopwords = map[string]bool{
	// articles / prepositions / conjunctions
	"a": true, "an": true, "the": true, "in": true, "on": true, "at": true,
	"to": true, "for": true, "of": true, "with": true, "and": true, "or": true,
	"but": true, "as": true, "by": true, "from": true, "into": true, "about": true,
	"than": true, "through": true, "between": true, "during": true, "before": true,
	"after": true, "above": true, "without": true, "within": true, "against": true,
	// pronouns / determiners
	"it": true, "its": true, "this": true, "that": true, "these": true, "those": true,
	"they": true, "them": true, "their": true, "we": true, "our": true, "you": true,
	"your": true, "he": true, "she": true, "his": true, "her": true, "i": true, "my": true,
	"all": true, "any": true, "each": true, "both": true, "some": true, "such": true,
	"same": true, "other": true, "own": true,
	// aux verbs / copulas
	"is": true, "are": true, "was": true, "were": true, "be": true, "been": true,
	"being": true, "do": true, "does": true, "did": true, "have": true, "has": true,
	"had": true, "will": true, "would": true, "can": true, "could": true, "should": true,
	"shall": true, "may": true, "might": true, "must": true, "need": true,
	// discourse fillers / hedges
	"not": true, "no": true, "yes": true, "ok": true, "okay": true, "so": true,
	"just": true, "now": true, "then": true, "also": true, "too": true, "very": true,
	"really": true, "actually": true, "basically": true, "literally": true,
	"well": true, "right": true, "even": true, "still": true, "already": true,
	"always": true, "never": true, "ever": true, "again": true, "maybe": true,
	"perhaps": true, "quite": true, "rather": true, "here": true, "there": true,
	"where": true, "when": true, "what": true, "which": true, "who": true, "how": true,
	"why": true, "whether": true, "if": true, "because": true, "since": true,
	"while": true, "although": true, "however": true, "therefore": true, "thus": true,
	"hence": true, "otherwise": true, "instead": true,
	// high-frequency generic verbs
	"get": true, "got": true, "go": true, "going": true, "come": true, "came": true,
	"make": true, "made": true, "take": true, "took": true, "give": true, "gave": true,
	"use": true, "used": true, "using": true, "see": true, "look": true, "think": true,
	"know": true, "want": true, "say": true, "said": true, "like": true, "let": true,
	"try": true, "keep": true, "put": true, "run": true, "work": true, "way": true,
	"mean": true, "means": true, "show": true, "call": true, "find": true, "set": true,
	"something": true, "anything": true, "nothing": true, "everything": true,
	"thing": true, "things": true, "kind": true, "type": true, "lot": true,
}

func tokenizeQuery(q string) map[string]bool {
	words := make(map[string]bool)
	for _, w := range strings.Fields(strings.ToLower(q)) {
		w = strings.Trim(w, ".,?!;:\"'()")
		if w != "" && !stopwords[w] && len(w) > 2 {
			words[w] = true
		}
	}
	return words
}

func score(text string, queryWords map[string]bool) float64 {
	lower := strings.ToLower(text)
	hits := 0
	for w := range queryWords {
		if strings.Contains(lower, w) {
			hits++
		}
	}
	if len(queryWords) == 0 {
		return 0
	}
	return float64(hits) / float64(len(queryWords))
}

// DistinctTopN selects n maximally dissimilar chunks using MMR-style greedy selection.
// On each iteration it picks the chunk with the minimum maximum word-overlap to any
// already-selected chunk, ensuring scenario seeds drawn from a job post are structurally
// distinct from one another. Order of the input slice is used as tiebreaker.
func DistinctTopN(chunks []Chunk, n int) []Chunk {
	if len(chunks) == 0 || n <= 0 {
		return nil
	}
	selected := make([]Chunk, 0, n)
	remaining := make([]Chunk, len(chunks))
	copy(remaining, chunks)

	// Seed: pick the first chunk (deterministic).
	selected = append(selected, remaining[0])
	remaining = remaining[1:]

	for len(selected) < n && len(remaining) > 0 {
		bestIdx := -1
		bestScore := 2.0 // higher than any possible overlap (max=1.0)

		for i, candidate := range remaining {
			// Max overlap between this candidate and any already-selected chunk.
			maxOverlap := 0.0
			for _, s := range selected {
				qWords := tokenizeQuery(s.Content + " " + s.Heading)
				ov := score(candidate.Content+" "+candidate.Heading, qWords)
				if ov > maxOverlap {
					maxOverlap = ov
				}
			}
			if maxOverlap < bestScore {
				bestScore = maxOverlap
				bestIdx = i
			}
		}

		if bestIdx < 0 {
			break
		}
		selected = append(selected, remaining[bestIdx])
		remaining = append(remaining[:bestIdx], remaining[bestIdx+1:]...)
	}
	return selected
}

func budgetFill(chunks []Chunk, k, tokenLimit int) []Chunk {
	var result []Chunk
	total := 0
	for _, c := range chunks {
		if len(result) >= k {
			break
		}
		if total+c.Tokens > tokenLimit {
			continue // skip this chunk, try next (greedy best-fit)
		}
		result = append(result, c)
		total += c.Tokens
	}
	return result
}
