package rag

import (
	"math"
	"sort"
	"strings"
)

const headingWeight = 2.5 // BM25F: heading tokens count 2.5x vs body tokens

// BM25ChunkIndex is a field-weighted BM25 index over a Chunk corpus (doc RAG).
// Heading tokens receive headingWeight bonus over body tokens at index time.
type BM25ChunkIndex struct {
	chunks []Chunk
	tfs    []map[string]int
	df     map[string]int
	cm     correctionMap
	avgdl  float64
	n      int
}

// BuildChunkIndex constructs the field-weighted index. Deterministic.
func BuildChunkIndex(chunks []Chunk) BM25ChunkIndex {
	idx := BM25ChunkIndex{
		chunks: chunks,
		tfs:    make([]map[string]int, len(chunks)),
		df:     make(map[string]int),
		n:      len(chunks),
	}
	totalTerms := 0
	for i, c := range chunks {
		tf := chunkTF(c)
		idx.tfs[i] = tf
		totalTerms += len(tf)
		for term := range tf {
			idx.df[term]++
		}
	}
	if idx.n > 0 {
		idx.avgdl = float64(totalTerms) / float64(idx.n)
	}
	idx.cm = buildCorrectionMap(idx.df)
	return idx
}

func (idx BM25ChunkIndex) Search(query string, opts SearchOpts) SearchResult {
	raw := tokenizeDoc(query)
	if len(raw) == 0 || idx.n == 0 {
		return SearchResult{Mode: idx.Mode()}
	}

	expanded, corrections := idx.expandQuery(raw)
	if len(expanded) == 0 {
		return SearchResult{Mode: idx.Mode(), Corrections: corrections}
	}

	k := opts.K
	if k <= 0 {
		k = 10
	}
	required := int(math.Ceil(float64(len(expanded)) * opts.MinMatchFrac))

	var hits []Hit
	for i, c := range idx.chunks {
		if required > 0 && matchCount(idx.tfs[i], expanded) < required {
			continue
		}
		s := idx.score(idx.tfs[i], expanded, len(idx.tfs[i]))
		if opts.ExactBoost > 0 && strings.Contains(strings.ToLower(c.Content), strings.ToLower(query)) {
			s *= opts.ExactBoost
		}
		if s < opts.MinScore {
			continue
		}
		hits = append(hits, chunkToHit(c, s))
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	return SearchResult{Hits: hits, Mode: idx.Mode(), Corrections: corrections}
}

func (idx BM25ChunkIndex) Mode() string { return "bm25-chunks" }

func (idx BM25ChunkIndex) expandQuery(raw map[string]int) (map[string]int, []string) {
	out := make(map[string]int, len(raw))
	var corrections []string
	for term, count := range raw {
		if idx.df[term] > 0 {
			out[term] = count
		} else if corrected, ok := idx.cm.correct(term); ok {
			out[corrected] += count
			corrections = append(corrections, term+" → "+corrected)
		}
	}
	return out, corrections
}

func (idx BM25ChunkIndex) score(docTF, qTerms map[string]int, docLen int) float64 {
	dl := float64(docLen)
	var total float64
	for term := range qTerms {
		tf := float64(docTF[term])
		if tf == 0 {
			continue
		}
		df := float64(idx.df[term])
		idf := math.Log((float64(idx.n)-df+0.5)/(df+0.5) + 1)
		tfNorm := (tf * (bm25K1 + 1)) / (tf + bm25K1*(1-bm25B+bm25B*dl/idx.avgdl))
		total += idf * tfNorm
	}
	return total
}

// ── NaiveRetriever — thin wrapper so naive TopK implements Retriever ─────────

// NaiveRetriever wraps the word-overlap TopK scorer as a Retriever.
// Used in the comparison endpoint to benchmark against BM25.
type NaiveRetriever struct {
	chunks []Chunk
}

func NewNaiveRetriever(chunks []Chunk) Retriever {
	return NaiveRetriever{chunks: chunks}
}

func (n NaiveRetriever) Search(query string, opts SearchOpts) SearchResult {
	k := opts.K
	if k <= 0 {
		k = 10
	}
	results := TopK(n.chunks, query, k, 1<<30)
	hits := make([]Hit, len(results))
	for i, c := range results {
		hits[i] = chunkToHit(c, c.Score)
	}
	return SearchResult{Hits: hits, Mode: n.Mode()}
}

func (n NaiveRetriever) Mode() string { return "naive" }

// ── shared helpers ────────────────────────────────────────────────────────────

// chunkTF builds a field-weighted term-frequency map for a Chunk.
// Heading tokens are multiplied by headingWeight before merging with body tokens.
func chunkTF(c Chunk) map[string]int {
	tf := tokenizeDoc(c.Content)
	for term, count := range tokenizeDoc(c.Heading) {
		tf[term] += int(float64(count)*headingWeight + 0.5)
	}
	return tf
}

func chunkToHit(c Chunk, score float64) Hit {
	snippet := c.Content
	if len(snippet) > 300 {
		snippet = snippet[:300] + "…"
	}
	src := c.File
	if c.Heading != "" {
		src += " > " + c.Heading
	}
	return Hit{
		Score:   score,
		Content: snippet,
		Source:  src,
		Meta:    map[string]string{"file": c.File, "heading": c.Heading},
	}
}

func matchCount(docTF, qTerms map[string]int) int {
	n := 0
	for term := range qTerms {
		if docTF[term] > 0 {
			n++
		}
	}
	return n
}
