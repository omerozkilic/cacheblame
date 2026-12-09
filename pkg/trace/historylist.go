package trace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// HistoryEntry is one line of `docker buildx history ls --format json`.
// buildx lists the newest record first.
type HistoryEntry struct {
	Ref               string // "<builder>/<node>/<id>"
	Builder, Node, ID string // the parts of Ref
	Name              string // buildx's display name
	Status            string // as buildx prints it: "Completed", "Error" or "Running"
	CreatedAt         time.Time
	CompletedAt       *time.Time // nil while running
	TotalSteps        int
	CompletedSteps    int
	CachedSteps       int
}

type wireHistoryEntry struct {
	Ref            string     `json:"ref"`
	Name           string     `json:"name"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	CompletedAt    *time.Time `json:"completed_at"`
	TotalSteps     int        `json:"total_steps"`
	CompletedSteps int        `json:"completed_steps"`
	CachedSteps    int        `json:"cached_steps"`
}

// DecodeHistoryList decodes the output of `docker buildx history ls --format
// json`: one JSON object per line. Blank lines are skipped; any other line
// that is not a record with a "<builder>/<node>/<id>" ref is an error.
func DecodeHistoryList(b []byte) ([]HistoryEntry, error) {
	var out []HistoryEntry
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var w wireHistoryEntry
		if err := json.Unmarshal(line, &w); err != nil {
			return nil, fmt.Errorf("decoding history list line %d: %w", n, err)
		}
		parts := strings.Split(w.Ref, "/")
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return nil, fmt.Errorf("decoding history list line %d: ref is not <builder>/<node>/<id>", n)
		}
		out = append(out, HistoryEntry{
			Ref: w.Ref, Builder: parts[0], Node: parts[1], ID: parts[2],
			Name: w.Name, Status: w.Status, CreatedAt: w.CreatedAt, CompletedAt: w.CompletedAt,
			TotalSteps: w.TotalSteps, CompletedSteps: w.CompletedSteps, CachedSteps: w.CachedSteps,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading history list: %w", err)
	}
	return out, nil
}
