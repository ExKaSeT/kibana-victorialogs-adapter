//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestQueryCoverage exercises the expanded query/agg translation against a live
// VictoriaLogs: full-text (match), a terms bucket with a metric sub-agg, a
// conditional filters bucket, and the structured unsupported_feature rejection.
//
// Requires a running VictoriaLogs (skips otherwise) — see victorialogs_e2e_test.go.
func TestQueryCoverage(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)

	runID := fmt.Sprintf("qcov%d", time.Now().UnixNano())
	docs := sampleLogs(runID)
	ingestJSONLine(t, base, docs)
	waitQueryable(t, base, runID, len(docs))

	srv := httptest.NewServer(newQueryProxy(base))
	t.Cleanup(srv.Close)

	scoped := func(inner string) string {
		return `{"size":0,"query":{"bool":{"must":[{"term":{"itest_id":"` + runID + `"}},` + inner + `]}}}`
	}

	// Full-text match: every istio log carries "GET" in _msg.
	t.Run("match full-text", func(t *testing.T) {
		body := scoped(`{"match":{"_msg":"GET"}}`)
		got := searchTotal(t, srv.URL, "logs", body)
		if got != 10 {
			t.Errorf("match GET = %d hits, want 10 (istio access logs)", got)
		}
	})

	// Terms bucket over service with an avg metric sub-agg, scoped to app logs.
	t.Run("terms agg with metric", func(t *testing.T) {
		body := `{"size":0,"query":{"bool":{"must":[{"term":{"itest_id":"` + runID + `"}},{"term":{"log_type":"application"}}]}},"aggs":{"by_service":{"terms":{"field":"service"},"aggs":{"avg_lat":{"avg":{"field":"latency_ms"}}}}}}`
		buckets := aggBuckets(t, srv.URL, "logs", body, "by_service")
		if len(buckets) == 0 {
			t.Fatalf("expected service buckets, got none")
		}
		for _, b := range buckets {
			if _, ok := b["avg_lat"]; !ok {
				t.Errorf("bucket %v missing avg_lat metric", b["key"])
			}
		}
	})

	// Conditional filters bucket: error vs non-error app logs.
	t.Run("filters cond bucket", func(t *testing.T) {
		body := `{"size":0,"query":{"bool":{"must":[{"term":{"itest_id":"` + runID + `"}},{"term":{"log_type":"application"}}]}},"aggs":{"split":{"filters":{"filters":{"errors":{"term":{"level":"error"}},"ok":{"term":{"level":"info"}}}}}}}`
		buckets := aggKeyedBuckets(t, srv.URL, "logs", body, "split")
		if _, ok := buckets["errors"]; !ok {
			t.Errorf("missing errors bucket in %v", buckets)
		}
		if _, ok := buckets["ok"]; !ok {
			t.Errorf("missing ok bucket in %v", buckets)
		}
	})

	// Unsupported feature surfaces a typed 400 unsupported_feature error.
	t.Run("unsupported feature 400", func(t *testing.T) {
		body := scoped(`{"knn":{"field":"vec","query_vector":[1,2],"k":1,"num_candidates":1}}`)
		resp, err := http.Post(srv.URL+"/logs/_search", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 for knn", resp.StatusCode)
		}
		var out struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode error body: %v (%s)", err, raw)
		}
		if out.Error.Type != "unsupported_feature" {
			t.Errorf("error.type = %q, want unsupported_feature", out.Error.Type)
		}
	})
}

func aggBuckets(t *testing.T, proxyURL, index, body, agg string) []map[string]any {
	t.Helper()
	resp, err := http.Post(proxyURL+"/"+index+"/_search", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Aggs map[string]struct {
			Buckets []map[string]any `json:"buckets"`
		} `json:"aggregations"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode aggs: %v (%s)", err, raw)
	}
	if out.Aggs[agg].Buckets == nil {
		t.Fatalf("agg %q missing buckets in %s", agg, raw)
	}
	return out.Aggs[agg].Buckets
}

func aggKeyedBuckets(t *testing.T, proxyURL, index, body, agg string) map[string]any {
	t.Helper()
	resp, err := http.Post(proxyURL+"/"+index+"/_search", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Aggs map[string]struct {
			Buckets map[string]any `json:"buckets"`
		} `json:"aggregations"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode aggs: %v (%s)", err, raw)
	}
	return out.Aggs[agg].Buckets
}
