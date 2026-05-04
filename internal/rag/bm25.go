package rag

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	bm25K1 = 1.5
	bm25B  = 0.75
)

// BM25Index is a pre-built inverted index over a PlyRecord corpus.
// Implements Retriever. Build once with BuildBM25Index; call Search repeatedly.
type BM25Index struct {
	records []PlyRecord
	tfs     []map[string]int // per-document stemmed+bigram term frequencies
	df      map[string]int   // document frequency per term
	cm      correctionMap    // SymSpell deletion map
	avgdl   float64
	n       int
}

// PlyResult is kept for internal use and the stats endpoint.
type PlyResult struct {
	Score float64
	PlyRecord
}

// BuildBM25Index constructs the inverted index with stemming, bigrams, and SymSpell. Deterministic.
func BuildBM25Index(records []PlyRecord) BM25Index {
	idx := BM25Index{
		records: records,
		tfs:     make([]map[string]int, len(records)),
		df:      make(map[string]int),
		n:       len(records),
	}
	totalTerms := 0
	for i, r := range records {
		tf := tokenizeDoc(r.Content)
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

// Search implements Retriever. Applies SymSpell correction, exact boost, and min-match.
// Deterministic: same inputs always produce the same ranked output.
func (idx BM25Index) Search(query string, opts SearchOpts) SearchResult {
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
	for i, rec := range idx.records {
		if required > 0 && matchCount(idx.tfs[i], expanded) < required {
			continue
		}
		s := idx.scoreBM25(idx.tfs[i], expanded, len(idx.tfs[i]))
		if opts.ExactBoost > 0 && strings.Contains(strings.ToLower(rec.Content), strings.ToLower(query)) {
			s *= opts.ExactBoost
		}
		if s < opts.MinScore {
			continue
		}
		hits = append(hits, plyToHit(rec, s))
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	if opts.HitSink != nil && len(hits) > 0 {
		opts.HitSink(hits, query)
	}
	return SearchResult{Hits: hits, Mode: idx.Mode(), Corrections: corrections}
}

func (idx BM25Index) Mode() string { return "bm25-ply" }

func (idx BM25Index) expandQuery(raw map[string]int) (map[string]int, []string) {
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

func (idx BM25Index) scoreBM25(docTF, qTerms map[string]int, docLen int) float64 {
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

// ── tokenization ─────────────────────────────────────────────────────────────

// tokenizeDoc extracts stemmed unigrams and adjacent-pair bigrams.
func tokenizeDoc(text string) map[string]int {
	tf := make(map[string]int)
	var prev string
	for _, w := range strings.Fields(strings.ToLower(text)) {
		w = strings.Trim(w, ".,?!;:\"'()[]{}")
		if w == "" || stopwords[w] || len(w) <= 2 {
			prev = ""
			continue
		}
		w = stem(w)
		tf[w]++
		if prev != "" {
			tf[prev+"_"+w]++
		}
		prev = w
	}
	return tf
}

// termFreq is the original unigram-only tokenizer used by the naive scorer.
func termFreq(text string) map[string]int {
	tf := make(map[string]int)
	for _, w := range strings.Fields(strings.ToLower(text)) {
		w = strings.Trim(w, ".,?!;:\"'()")
		if w != "" && !stopwords[w] && len(w) > 2 {
			tf[w]++
		}
	}
	return tf
}

// ── SymSpell correction map ───────────────────────────────────────────────────

type correctionMap map[string][]string

func buildCorrectionMap(vocab map[string]int) correctionMap {
	cm := make(correctionMap)
	for term := range vocab {
		for _, variant := range deletionVariants(term) {
			if _, inVocab := vocab[variant]; !inVocab {
				cm[variant] = append(cm[variant], term)
			}
		}
	}
	return cm
}

func deletionVariants(word string) []string {
	runes := []rune(word)
	variants := make([]string, len(runes))
	for i := range runes {
		variants[i] = string(runes[:i]) + string(runes[i+1:])
	}
	return variants
}

func (cm correctionMap) correct(term string) (string, bool) {
	candidates, ok := cm[term]
	if !ok || len(candidates) == 0 {
		return term, false
	}
	return candidates[0], true
}

// ── attribution ───────────────────────────────────────────────────────────────

func plyToHit(r PlyRecord, score float64) Hit {
	snippet := r.Content
	if len(snippet) > 300 {
		snippet = snippet[:300] + "…"
	}
	prefix := r.SessionID
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	return Hit{
		Score:   score,
		Content: snippet,
		Source:  r.Date + " | " + r.Role + " | session:" + prefix,
		Meta: map[string]string{
			"session_id": r.SessionID,
			"date":       r.Date,
			"role":       r.Role,
			"timestamp":  r.Timestamp,
			"line":       strconv.Itoa(r.LineNum),
		},
	}
}
