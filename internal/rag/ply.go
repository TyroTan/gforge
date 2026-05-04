package rag

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// PlyRecord is one conversation turn loaded from a ply_sessions JSONL file.
type PlyRecord struct {
	SessionID string // from filename (without .jsonl)
	Date      string // YYYY-MM-DD from parent directory name
	Role      string // "human" | "assistant"
	Timestamp string // ISO-8601 from the record
	Content   string
	LineNum   int
}

// LoadPlyRecords walks plyDir (ply_sessions/) and returns all turns across all sessions.
// Directory layout expected: plyDir/YYYY-MM-DD/<session-id>.jsonl
func LoadPlyRecords(plyDir string) ([]PlyRecord, error) {
	dateDirs, err := os.ReadDir(plyDir)
	if err != nil {
		return nil, err
	}
	var records []PlyRecord
	for _, de := range dateDirs {
		if !de.IsDir() {
			continue
		}
		date := de.Name()
		sessionFiles, err := os.ReadDir(filepath.Join(plyDir, date))
		if err != nil {
			continue
		}
		for _, sf := range sessionFiles {
			if !strings.HasSuffix(sf.Name(), ".jsonl") {
				continue
			}
			sessionID := strings.TrimSuffix(sf.Name(), ".jsonl")
			recs, err := loadPlyFile(filepath.Join(plyDir, date, sf.Name()), sessionID, date)
			if err != nil {
				continue
			}
			records = append(records, recs...)
		}
	}
	return records, nil
}

func loadPlyFile(path, sessionID, date string) ([]PlyRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var records []PlyRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		var entry struct {
			TS      string `json:"ts"`
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(sc.Bytes(), &entry); err != nil || entry.Content == "" {
			continue
		}
		records = append(records, PlyRecord{
			SessionID: sessionID,
			Date:      date,
			Role:      entry.Role,
			Timestamp: entry.TS,
			Content:   entry.Content,
			LineNum:   line,
		})
	}
	return records, sc.Err()
}
