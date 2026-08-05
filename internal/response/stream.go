package response

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// StreamSearch reads VictoriaLogs NDJSON and writes an ES _search response
// directly to w, one hit at a time, without buffering the full result set.
// total is written as hits.total; nil omits it (track_total_hits=false).
// Returns the number of hits streamed. Once the first byte is written the
// response envelope is committed, so callers must treat errors as mid-stream.
func StreamSearch(w io.Writer, r io.Reader, index string, total *ESTotal) (int, error) {
	if index == "" {
		index = defaultIndex
	}

	bw := bufio.NewWriter(w)
	if err := writeStreamPrefix(bw, total); err != nil {
		return 0, err
	}

	n := 0
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, aggsScannerInitBuf), aggsScannerMaxBuf)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			return n, fmt.Errorf("parse NDJSON line: %w", err)
		}
		if err := writeStreamHit(bw, index, entry, n > 0); err != nil {
			return n, err
		}
		n++
	}
	if err := scanner.Err(); err != nil {
		return n, fmt.Errorf("read NDJSON: %w", err)
	}

	maxScore := 0.0
	if n > 0 {
		maxScore = hitScore
	}
	if _, err := fmt.Fprintf(bw, `],"max_score":%g}}`, maxScore); err != nil {
		return n, err
	}
	return n, bw.Flush()
}

func writeStreamPrefix(w io.Writer, total *ESTotal) error {
	if _, err := io.WriteString(w, `{"took":0,"timed_out":false,"_shards":{"total":1,"successful":1,"skipped":0,"failed":0},"hits":{`); err != nil {
		return err
	}
	if total != nil {
		data, err := json.Marshal(total)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, `"total":%s,`, data); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, `"hits":[`)
	return err
}

func writeStreamHit(w io.Writer, index string, entry map[string]any, needComma bool) error {
	if needComma {
		if _, err := io.WriteString(w, ","); err != nil {
			return err
		}
	}
	hit := ESHit{
		Index:  index,
		ID:     generateID(entry),
		Score:  hitScore,
		Source: toSource(entry),
	}
	data, err := json.Marshal(hit)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
