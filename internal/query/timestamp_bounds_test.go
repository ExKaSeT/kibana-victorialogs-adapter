package query

import (
	"strings"
	"testing"
	"time"
)

func TestExtractTimestampWindowPreservesBounds(t *testing.T) {
	body := []byte(`{"query":{"bool":{"filter":[
		{"range":{"@timestamp":{"gt":"2026-07-01T09:00:00.123","lte":"2026-07-01T09:01:00.456","time_zone":"+02:00"}}},
		{"range":{"@timestamp":{"lt":"2026-07-01T07:05:00Z"}}}
	]}}}`)
	stripped, window, err := ExtractTimeRange(body)
	if err != nil {
		t.Fatal(err)
	}
	if got := window.Start.UTC().Format(time.RFC3339Nano); got != "2026-07-01T07:00:00.123000001Z" {
		t.Errorf("inclusive start = %s", got)
	}
	if got := window.End.UTC().Format(time.RFC3339Nano); got != "2026-07-01T07:01:00.456000001Z" {
		t.Errorf("exclusive end = %s", got)
	}
	if !strings.Contains(string(stripped), `"lt":"2026-07-01T07:05:00Z"`) {
		t.Fatalf("second filter disappeared: %s", stripped)
	}
}
