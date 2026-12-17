//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/proxy"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

func TestVictoriaLogsUserQueryPipelinePolicy(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)

	runID := fmt.Sprintf("pipe%d", time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Minute)
	docs := []map[string]any{
		{"_time": now.Add(-3 * time.Minute).Format(time.RFC3339), "_id": "keep1", "itest_id": runID, "service": "z"},
		{"_time": now.Add(-2 * time.Minute).Format(time.RFC3339), "_id": "exclude", "itest_id": runID, "service": "a"},
		{"_time": now.Add(-time.Minute).Format(time.RFC3339), "_id": "keep2", "itest_id": runID, "service": "q"},
	}
	ingestJSONLine(t, base, docs)
	waitQueryable(t, base, runID, len(docs))

	cfg := metadata.RegistryConfig{
		Cache:        cache.NewFieldCache(cache.Config{VLURL: base}),
		StreamFields: []string{"service"},
	}
	p := proxy.New(proxy.Options{
		VL: backend.NewVL(base), Translator: query.New(), Metadata: metadata.NewRegistry(cfg), Logger: slog.Default(),
	})
	search := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
		return rec
	}
	for _, queryType := range []string{"query_string", "simple_query_string"} {
		t.Run(queryType, func(t *testing.T) {
			body := fmt.Sprintf(`{"size":1,"query":{%q:{"query":%q}}}`, queryType, "itest_id:"+runID+" | copy other as service")
			rec := search(body)
			var out struct{ Error struct{ Type string } }
			if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Error.Type != "unsupported_feature" {
				t.Fatalf("status = %d, response = %s; want 400 unsupported_feature", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), runID) {
				t.Fatal("response contains rejected query text")
			}
		})
	}

	// The same endpoint accepts an ordinary fieldless filter and a stream
	// exclusion, generating its own bounded sort, count and histogram stages.
	body := fmt.Sprintf(`{"size":1,"track_total_hits":true,"sort":[{"@timestamp":"asc"},{"_doc":"asc"}],"query":{"bool":{"filter":{"query_string":{"query":%q}},"must_not":{"terms":{"service":["a","b"]}}}},"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m","min_doc_count":1}}}}`, "itest_id:"+runID)
	rec := search(body)
	var out struct {
		Hits         response.ESHits
		Aggregations map[string]struct{ Buckets []response.ESAggBucket }
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("status = %d, response = %s", rec.Code, rec.Body)
	}
	if len(out.Hits.Hits) != 1 || out.Hits.Hits[0].ID != "keep1" || out.Hits.Total != (response.ESTotal{Value: 2, Relation: "eq"}) {
		t.Fatalf("incorrect sorted hits or total: %+v", out.Hits)
	}
	buckets := out.Aggregations["minutes"].Buckets
	if len(buckets) != 2 || buckets[0].DocCount != 1 || buckets[1].DocCount != 1 {
		t.Fatalf("incorrect histogram: %+v", buckets)
	}
}
