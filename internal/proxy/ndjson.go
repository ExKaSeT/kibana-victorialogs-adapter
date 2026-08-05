package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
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
		lines = append(lines, json.RawMessage(line))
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

func msearchError(status int, typ, reason string) map[string]any {
	if typ == "" {
		typ = "status_exception"
	}
	return map[string]any{
		"error":  map[string]any{"type": typ, "reason": reason},
		"status": status,
	}
}
