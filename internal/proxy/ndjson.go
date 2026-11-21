package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	// Path suffixes for log-query sub-routes.
	msearchPathSuffix = "/_msearch"
	scrollPath        = "/_search/scroll"

	// NDJSON scanner buffer sizes.
	ndjsonScannerInit = 64 * 1024
	ndjsonScannerMax  = 10 * 1024 * 1024
)

func parseNDJSON(body []byte) ([]json.RawMessage, error) {
	var lines []json.RawMessage
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, ndjsonScannerInit), ndjsonScannerMax)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if !json.Valid(line) {
			return nil, fmt.Errorf("invalid NDJSON line: %s", string(line))
		}
		lines = append(lines, json.RawMessage(bytes.Clone(line)))
	}

	if len(lines) == 0 {
		return nil, fmt.Errorf("empty _msearch body")
	}

	if len(lines)%2 != 0 {
		return nil, fmt.Errorf("msearch expects paired header/body lines, got %d lines", len(lines))
	}

	return lines, scanner.Err()
}

func isMSearch(path string) bool {
	return strings.HasSuffix(path, msearchPathSuffix)
}

func isScrollContinue(path string) bool {
	return strings.HasSuffix(path, scrollPath)
}

type msearchHeader struct {
	Index             json.RawMessage `json:"index"`
	IgnoreUnavailable *bool           `json:"ignore_unavailable"`
}

func parseMSearchHeader(header json.RawMessage, fallback string) ([]string, *bool, error) {
	var entry msearchHeader
	if err := json.Unmarshal(header, &entry); err != nil {
		return nil, nil, fmt.Errorf("invalid msearch header: %w", err)
	}
	var names []string
	var index string
	if len(entry.Index) == 0 || json.Unmarshal(entry.Index, &index) == nil {
		if index == "" {
			index = fallback
		}
		names = []string{index}
	} else if err := json.Unmarshal(entry.Index, &names); err != nil {
		return nil, nil, fmt.Errorf("invalid msearch index: %w", err)
	}
	var indices []string
	for _, name := range names {
		for _, index := range strings.Split(name, ",") {
			if index = strings.TrimSpace(index); index != "" {
				indices = append(indices, index)
			}
		}
	}
	if len(indices) == 0 {
		indices = []string{fallback}
	}
	return indices, entry.IgnoreUnavailable, nil
}

func msearchIndexNotFound(index string) map[string]any {
	reason := "no such index [" + index + "]"
	const typ = "index_not_found_exception"
	return map[string]any{
		"error": map[string]any{
			"type": typ, "reason": reason, "index": index,
			"root_cause": []map[string]string{{"type": typ, "reason": reason, "index": index}},
		},
		"status": http.StatusNotFound,
	}
}

func msearchError(status int, typ, reason string) map[string]any {
	if typ == "" {
		typ = "status_exception"
	}
	return map[string]any{
		"error":  map[string]any{"type": typ, "reason": reason},
		"status": status,
	}
}
