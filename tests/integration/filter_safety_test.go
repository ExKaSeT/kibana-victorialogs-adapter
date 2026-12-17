//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/proxy"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

func TestVictoriaLogsSafeDSLFilters(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)
	runID := fmt.Sprintf("r17%d", time.Now().UnixNano())
	field := `sample"\| limit 0 || field`
	literal := `alpha"\| limit 0 || tail`
	now := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	var docs []map[string]any
	for i, v := range []string{literal, "alphabet", "other", "alphaX", "tailing", "alphabets"} {
		docs = append(docs, map[string]any{"_time": now.Add(time.Duration(i) * time.Second).Format(time.RFC3339), "_id": fmt.Sprint(i), "itest_id": runID, field: v})
	}
	ingestJSONLine(t, base, docs)
	waitQueryable(t, base, runID, len(docs))
	p := newQueryProxy(base)
	keyword := proxy.New(proxy.Options{VL: backend.NewVL(base), Translator: query.New().WithLogFields(nil, map[string]string{field: "keyword"}, nil), Logger: slog.Default()})
	for _, tc := range []struct {
		kind, value, ids string
	}{
		{"wildcard", "alpha*", "0 1 3 5"},
		{"wildcard", "alphabet", "1"},
		{"wildcard", "a?pha*", "0 1 3 5"},
		{"wildcard", "*tail", "0"},
		{"wildcard", `alpha"\\| limit 0 || t?il`, "0"},
		{"prefix", "alpha", "0 1 3 5"},
		{"prefix", `alpha"\|`, "0"},
		{"regexp", `alpha[XY]|alphabet`, "1 3 5"},
		{"regexp", `alpha"\\\| limit 0 \|\| tail`, "0"},
		{"fuzzy", literal, "0"},
	} {
		t.Run(tc.kind+"/"+tc.value, func(t *testing.T) {
			clause, _ := json.Marshal(map[string]any{tc.kind: map[string]any{field: tc.value}})
			body := fmt.Sprintf(`{"size":10,"track_total_hits":true,"sort":[{"@timestamp":"asc"},{"_doc":"asc"}],"query":{"bool":{"filter":[{"term":{"itest_id":%q}},%s]}},"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m","min_doc_count":1}}}}`, runID, clause)
			for _, handler := range []http.Handler{p, keyword} {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
				var out struct {
					Hits         response.ESHits
					Aggregations map[string]struct{ Buckets []response.ESAggBucket }
				}
				if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
				}
				buckets := out.Aggregations["minutes"].Buckets
				want := strings.Fields(tc.ids)
				var ids []string
				for _, hit := range out.Hits.Hits {
					ids = append(ids, hit.ID)
				}
				if !slices.Equal(ids, want) || out.Hits.Total.Value != len(want) || len(buckets) != 1 || buckets[0].DocCount != int64(len(want)) {
					t.Fatalf("expected IDs %v, got IDs=%v total=%d buckets=%+v", want, ids, out.Hits.Total.Value, buckets)
				}
			}
		})
	}
}

func TestVictoriaLogsCompositeMetricAfterFieldNames(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)
	runID := fmt.Sprintf("r17composite%d", time.Now().UnixNano())
	now := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	var docs []map[string]any
	for _, row := range []struct {
		first, second string
		amount        int
	}{{"1", "1", 2}, {"1", "1", 3}, {"1", "2", 7}, {"2", "1", 11}, {"2", "2", 13}} {
		docs = append(docs, map[string]any{"_time": now, "itest_id": runID, "sample field": row.first, "sample": row.second, "amount": row.amount})
	}
	ingestJSONLine(t, base, docs)
	waitQueryable(t, base, runID, len(docs))
	p := newQueryProxy(base)
	type metric struct {
		count int
		sum   float64
	}
	for _, tc := range []struct {
		name, sources, cursor string
		keys                  []string
		full                  map[string]metric
		remaining             []string
	}{
		{"plain", `[{"key":{"terms":{"field":"sample"}}}]`, `{"key":"1"}`, []string{"key"}, map[string]metric{"1": {3, 16}, "2": {2, 20}}, []string{"2"}},
		{"quoted", `[{"key":{"terms":{"field":"sample field"}}}]`, `{"key":"1"}`, []string{"key"}, map[string]metric{"1": {3, 12}, "2": {2, 24}}, []string{"2"}},
		{"compound", `[{"first":{"terms":{"field":"sample field"}}},{"second":{"terms":{"field":"sample"}}}]`, `{"first":"1","second":"1"}`, []string{"first", "second"}, map[string]metric{"1/1": {2, 5}, "1/2": {1, 7}, "2/1": {1, 11}, "2/2": {1, 13}}, []string{"1/2", "2/1", "2/2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			search := func(after string) map[string]metric {
				t.Helper()
				body := fmt.Sprintf(`{"size":0,"track_total_hits":false,"query":{"term":{"itest_id":%q}},"aggs":{"c":{"composite":{"size":10,"sources":%s%s},"aggs":{"total":{"sum":{"field":"amount"}}}}}}`, runID, tc.sources, after)
				rec := httptest.NewRecorder()
				p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
				var out struct {
					Aggregations map[string]struct {
						Buckets []struct {
							Key      map[string]string
							DocCount int `json:"doc_count"`
							Total    struct{ Value float64 }
						}
					}
				}
				if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
				}
				got := make(map[string]metric)
				for _, bucket := range out.Aggregations["c"].Buckets {
					parts := make([]string, len(tc.keys))
					for i, key := range tc.keys {
						parts[i] = bucket.Key[key]
					}
					key := strings.Join(parts, "/")
					if _, ok := got[key]; ok {
						t.Fatalf("duplicate bucket %q", key)
					}
					got[key] = metric{bucket.DocCount, bucket.Total.Value}
				}
				return got
			}
			full := search("")
			if !maps.Equal(full, tc.full) {
				t.Fatalf("full buckets and metrics = %v, want %v", full, tc.full)
			}
			wantAfter := make(map[string]metric)
			for _, key := range tc.remaining {
				wantAfter[key] = full[key]
			}
			if after := search(`,"after":` + tc.cursor); !maps.Equal(after, wantAfter) {
				t.Fatalf("after buckets and metrics = %v, want %v", after, wantAfter)
			}
		})
	}
}
