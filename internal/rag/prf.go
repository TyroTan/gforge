package rag

import (
	"sort"
	"strings"
)

// PRFOpts configures pseudo-relevance feedback.
type PRFOpts struct {
	TopTerms int     // terms to extract from top-1 result (default 5)
	Rounds   int     // PRF passes (default 1; >1 rarely helps on small corpora)
}

// PRFRetriever wraps any Retriever and adds pseudo-relevance feedback.
// On Search: runs a first pass to get top-1, extracts its highest-frequency
// terms, appends them to the query, then runs a second pass.
//
// Composability: PRFRetriever knows nothing about the wrapped scorer.
// WithPRF(BuildChunkIndex(chunks), opts) and WithPRF(BM25PlyIndex, opts)
// are equally valid.
type PRFRetriever struct {
	base Retriever
	opts PRFOpts
}

func WithPRF(base Retriever, opts PRFOpts) Retriever {
	if opts.TopTerms <= 0 {
		opts.TopTerms = 5
	}
	if opts.Rounds <= 0 {
		opts.Rounds = 1
	}
	return &PRFRetriever{base: base, opts: opts}
}

func (p *PRFRetriever) Search(query string, opts SearchOpts) SearchResult {
	seed := p.base.Search(query, SearchOpts{K: 1})
	if len(seed.Hits) == 0 {
		return p.base.Search(query, opts)
	}

	expanded := query
	var addedTerms []string
	for range p.opts.Rounds {
		terms := extractTopTerms(seed.Hits[0].Content, p.opts.TopTerms)
		addedTerms = append(addedTerms, terms...)
		expanded += " " + strings.Join(terms, " ")
		if p.opts.Rounds > 1 {
			seed = p.base.Search(expanded, SearchOpts{K: 1})
			if len(seed.Hits) == 0 {
				break
			}
		}
	}

	result := p.base.Search(expanded, opts)
	result.Expanded = dedupe(addedTerms)
	result.Mode = p.Mode()
	return result
}

func (p *PRFRetriever) Mode() string { return "prf(" + p.base.Mode() + ")" }

// extractTopTerms returns the n highest-frequency stemmed terms from content,
// excluding terms that are too short or already in stopwords.
func extractTopTerms(content string, n int) []string {
	tf := tokenizeDoc(content)
	type kv struct {
		term  string
		count int
	}
	pairs := make([]kv, 0, len(tf))
	for t, c := range tf {
		pairs = append(pairs, kv{t, c})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].count > pairs[j].count })
	terms := make([]string, 0, n)
	for i := 0; i < n && i < len(pairs); i++ {
		terms = append(terms, pairs[i].term)
	}
	return terms
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
