package response

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"example.com/kibana-victorialogs-adapter/internal/logfields"
)

const (
	defaultIndex   = "logs"
	timestampField = "@timestamp"
	vlTimeField    = "_time"
	vlHitIDField   = "_id"
	hitScore       = 1.0
	idHexLen       = 16
)

// Format reads VictoriaLogs NDJSON output (one JSON object per line)
// and returns an ES _search response. _time fields are remapped to @timestamp.
func Format(r io.Reader, index string) (*ESSearchResponse, error) {
	hits := []ESHit{}
	if err := ScanHits(r, index, func(hit ESHit) error {
		hits = append(hits, hit)
		return nil
	}); err != nil {
		return nil, err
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

// ScanHits visits VictoriaLogs hits without buffering the full result set.
// Each hit owns its decoded source, which the visitor may retain.
func ScanHits(r io.Reader, index string, visit func(ESHit) error) error {
	if index == "" {
		index = defaultIndex
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, aggsScannerInitBuf), aggsScannerMaxBuf)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			return fmt.Errorf("parse NDJSON line: %w", err)
		}
		if entry == nil {
			entry = map[string]any{}
		}
		if err := visit(makeHit(index, entry)); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read NDJSON: %w", err)
	}
	return nil
}

func makeHit(index string, entry map[string]any) ESHit {
	logfields.RestoreEmptyStrings(entry)
	// Collectors can carry an assigned Elasticsearch ID in the reserved _id
	// field. Existing records still use the hash of their original fields.
	id, _ := entry[vlHitIDField].(string)
	if id == "" {
		id = generateID(entry)
	}
	delete(entry, vlHitIDField)
	if ts, ok := entry[vlTimeField]; ok {
		entry[timestampField] = ts
		delete(entry, vlTimeField)
	}
	return ESHit{Index: index, ID: id, Score: hitScore, Source: entry}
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
