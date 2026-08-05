package response

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

const (
	defaultIndex   = "logs"
	timestampField = "@timestamp"
	vlTimeField    = "_time"
	hitScore       = 1.0
	idHexLen       = 16
)

// Format reads VictoriaLogs NDJSON output (one JSON object per line)
// and returns an ES _search response. _time fields are remapped to @timestamp.
func Format(r io.Reader, index string) (*ESSearchResponse, error) {
	if index == "" {
		index = defaultIndex
	}

	var hits []ESHit
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, aggsScannerInitBuf), aggsScannerMaxBuf)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, fmt.Errorf("parse NDJSON line: %w", err)
		}
		hits = append(hits, ESHit{
			Index:  index,
			ID:     generateID(entry),
			Score:  hitScore,
			Source: toSource(entry),
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read NDJSON: %w", err)
	}

	maxScore := 0.0
	if len(hits) > 0 {
		maxScore = hitScore
	}
	return &ESSearchResponse{
		TimedOut: false,
		Shards:   ESShard{Total: 1, Successful: 1},
		Hits: ESHits{
			Total:    ESTotal{Value: len(hits), Relation: "eq"},
			MaxScore: maxScore,
			Hits:     hits,
		},
	}, nil
}

func toSource(entry map[string]any) map[string]any {
	source := make(map[string]any, len(entry))
	for k, v := range entry {
		if k == vlTimeField {
			source[timestampField] = v
		} else {
			source[k] = v
		}
	}
	return source
}

func generateID(entry map[string]any) string {
	keys := make([]string, 0, len(entry))
	for k := range entry {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s:%v|", k, entry[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:idHexLen]
}
