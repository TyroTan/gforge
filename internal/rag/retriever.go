package rag

import (
	"os"
	"path/filepath"
	"strings"
)

// Retriever is the single interface for all RAG retrieval implementations.
// Implementations: BM25Index, BM25ChunkIndex, NaiveRetriever, PRFRetriever.
// Composability is enforced: PRFRetriever wraps any Retriever without knowing its type.
type Retriever interface {
	Search(query string, opts SearchOpts) SearchResult
	Mode() string
}

// SearchOpts carries all tuning parameters. Zero value is safe — disables all extensions.
type SearchOpts struct {
	K            int      // max results (0 → implementation default)
	MinScore     float64  // minimum score threshold (0 → no filter)
	MinMatchFrac float64  // min fraction of query terms that must hit (0 → disabled)
	ExactBoost   float64  // score multiplier when query appears verbatim (0 → disabled)
	HitSink      func(hits []Hit, query string) // F9.2: called with final hit list; nil = disabled
}

// Hit is one result from any Retriever — unified regardless of underlying corpus.
type Hit struct {
	Score   float64           `json:"score"`
	Content string            `json:"content"`
	Source  string            `json:"source"`
	Meta    map[string]string `json:"meta,omitempty"`
}

// SearchResult is the unified output of any Retriever.Search call.
type SearchResult struct {
	Hits        []Hit    `json:"hits"`
	Mode        string   `json:"mode"`
	Corrections []string `json:"corrections,omitempty"` // SymSpell corrections applied
	Expanded    []string `json:"expanded,omitempty"`    // PRF-added terms
}

// LoadMDChunksByFiles reads only the named .md files from dir and chunks them.
// Used by the MCP server to serve split corpora (default vs platform).
func LoadMDChunksByFiles(dir string, filenames []string, maxChunkTokens int) ([]Chunk, error) {
	files := make(map[string]string, len(filenames))
	for _, name := range filenames {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		files[name] = string(b)
	}
	return ChunkFiles(files, maxChunkTokens), nil
}

// LoadMDChunks reads all root-level .md files from dir and chunks them.
// Used by both the MCP server and the HTTP comparison endpoint.
func LoadMDChunks(dir string, maxChunkTokens int) ([]Chunk, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make(map[string]string)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		files[e.Name()] = string(b)
	}
	return ChunkFiles(files, maxChunkTokens), nil
}
