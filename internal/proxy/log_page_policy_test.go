package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
)

func TestLogPageRejectsUnboundedReads(t *testing.T) {
	for _, tc := range []struct{ name, options, reason string }{
		{"column", `"sort":[{"container.name":"asc"}]`, `Sorting by "container.name"`},
		{"column added in Discover", `"sort":[{"@timestamp":"desc"},{"container.name":"asc"},{"_doc":"desc"}]`, `Sorting by "container.name"`},
		{"offset", `"from":1`, "Nonzero from (1)"},
		{"collapse", `"collapse":{"field":"container.name"}`, `Collapse by "container.name"`},
		{"time without tiebreaker", `"sort":[{"@timestamp":"desc"}]`, "@timestamp followed by _doc"},
		{"time with custom missing", `"sort":[{"@timestamp":{"missing":"_last"}},"_doc"]`, "missing"},
		{"time with custom format", `"sort":[{"@timestamp":{"format":"epoch_millis"}},"_doc"]`, "epoch_millis"},
	} {
		for _, endpoint := range []string{"/_search", "/_async_search"} {
			t.Run(tc.name+endpoint, func(t *testing.T) {
				p, queries := logPagePolicyProxy(t)
				body := `{"size":1,"track_total_hits":true,"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m"}}},` + tc.options + `}`
				rec := httptest.NewRecorder()
				p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs"+endpoint, strings.NewReader(body)))
				var result logPagePolicyResult
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusBadRequest {
					t.Errorf("HTTP %d: %s, expected 400", rec.Code, rec.Body)
				}
				checkLogPageRejection(t, result, tc.reason)
				if len(queries) != 0 {
					t.Errorf("unexpected VictoriaLogs queries: %d (first: %+v)", len(queries), <-queries)
				}
			})
		}
	}
}

func TestMSearchRejectsOnlyUnboundedLogPage(t *testing.T) {
	p, queries := logPagePolicyProxy(t)
	body := "{}\n" + `{"size":1,"track_total_hits":false,"sort":[{"@timestamp":"desc"},{"_doc":"desc"}]}` + "\n" +
		"{}\n" + `{"size":1,"sort":[{"container.name":"asc"}]}` + "\n"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_msearch", strings.NewReader(body)))
	var result struct{ Responses []logPagePolicyResult }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK || len(result.Responses) != 2 {
		t.Fatalf("HTTP %d: %s, expected a two-item batch", rec.Code, rec.Body)
	}
	if hits := result.Responses[0].Hits.Hits; len(hits) != 1 || hits[0].ID != "first" || result.Responses[0].Error.Type != "" {
		t.Errorf("unexpected successful item: %+v", result.Responses[0])
	}
	if result.Responses[1].Status != http.StatusBadRequest {
		t.Errorf("unexpected status for rejected item: %+v", result.Responses[1])
	}
	checkLogPageRejection(t, result.Responses[1], `Sorting by "container.name"`)
	if len(queries) != 1 || (<-queries).limit != "2" {
		t.Error("expected only the allowed page query with limit=2")
	}
}

func TestLogPageMatchNone(t *testing.T) {
	for _, tc := range []struct {
		name, body, rejectedSort, logsQL string
	}{
		{"unsupported sort", `{"size":1,"sort":["container.name"],"query":{"match_none":{}}}`, `Sorting by "container.name"`, ""},
		{"unsupported sort with global", `{"size":1,"sort":["container.name"],"query":{"match_none":{}},"aggs":{"all":{"global":{}}}}`, `Sorting by "container.name"`, ""},
		{"supported sort", `{"size":1,"sort":["@timestamp","_doc"],"query":{"match_none":{}}}`, "", ""},
		{"global without hits", `{"size":0,"sort":["container.name"],"query":{"match_none":{}},"aggs":{"all":{"global":{}}}}`, "", "* | stats count() as count"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, queries := logPagePolicyProxy(t)
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(tc.body)))
			var result struct {
				logPagePolicyResult
				Response *struct {
					Hits struct {
						Hits  []json.RawMessage
						Total struct {
							Value    int
							Relation string
						}
					}
					Aggregations map[string]struct {
						DocCount int `json:"doc_count"`
					}
				}
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if tc.rejectedSort != "" {
				if rec.Code != http.StatusBadRequest {
					t.Errorf("HTTP %d: %s, expected 400", rec.Code, rec.Body)
				}
				checkLogPageRejection(t, result.logPagePolicyResult, tc.rejectedSort)
			} else if rec.Code != http.StatusOK || result.Response == nil || result.Response.Hits.Hits == nil ||
				len(result.Response.Hits.Hits) != 0 || result.Response.Hits.Total.Value != 0 || result.Response.Hits.Total.Relation != "eq" {
				t.Errorf("HTTP %d: %s, expected empty hits with an exact total of zero", rec.Code, rec.Body)
			}
			if tc.logsQL != "" {
				if result.Response == nil || result.Response.Aggregations["all"].DocCount != 1 {
					t.Errorf("response = %s, expected global doc_count of 1", rec.Body)
				}
				if len(queries) != 1 || (<-queries).logsQL != tc.logsQL {
					t.Errorf("expected only the global query %q", tc.logsQL)
				}
			} else if len(queries) != 0 {
				t.Errorf("unexpected VictoriaLogs queries: %d (first: %+v)", len(queries), <-queries)
			}
		})
	}
}

func TestLogPageKeepsValidationAndAggregationOnly(t *testing.T) {
	for _, tc := range []struct {
		name, body, errorType, aggregation string
	}{
		{"invalid query DSL", `{"size":1,"sort":["container.name"],"query":{"bool":{"must":7}}}`, "status_exception", ""},
		{"invalid cursor", `{"size":1,"sort":["@timestamp"],"search_after":["invalid-date"]}`, "illegal_argument_exception", ""},
		{"histogram without hits", `{"size":0,"from":1,"sort":["container.name"],"track_total_hits":false,"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m"}}}}`, "", " | stats by (_time:1m) count() as count"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, queries := logPagePolicyProxy(t)
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(tc.body)))
			if tc.aggregation != "" {
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"minutes":{"buckets":[`) {
					t.Errorf("HTTP %d: %s, expected histogram buckets", rec.Code, rec.Body)
				}
				if len(queries) != 1 || !strings.HasSuffix((<-queries).logsQL, tc.aggregation) {
					t.Error("expected only the histogram query")
				}
				return
			}
			var result logPagePolicyResult
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusBadRequest || result.Error.Type != tc.errorType {
				t.Errorf("HTTP %d: %s, expected 400 %s", rec.Code, rec.Body, tc.errorType)
			}
			if len(queries) != 0 {
				t.Errorf("unexpected VictoriaLogs queries: %d (first: %+v)", len(queries), <-queries)
			}
		})
	}
}

type logPagePolicyResult struct {
	Status int
	Error  struct{ Type, Reason string }
	Hits   struct {
		Hits []struct {
			ID string `json:"_id"`
		}
	}
}

func checkLogPageRejection(t *testing.T, got logPagePolicyResult, reason string) {
	t.Helper()
	if got.Error.Type != "unsupported_feature" || !strings.Contains(got.Error.Reason, reason) {
		t.Errorf("error = %+v, want unsupported_feature mentioning %q", got.Error, reason)
	}
}

type logPageBackendQuery struct{ logsQL, limit string }

func logPagePolicyProxy(t *testing.T) (*Proxy, chan logPageBackendQuery) {
	t.Helper()
	queries := make(chan logPageBackendQuery, 8)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/select/logsql/field_names":
			fmt.Fprintln(w, `{"values":[{"value":"container.name"}]}`)
		case "/select/logsql/query":
			logsQL := r.FormValue("query")
			queries <- logPageBackendQuery{logsQL: logsQL, limit: r.FormValue("limit")}
			if strings.Contains(logsQL, "stats") {
				fmt.Fprintln(w, `{"_time":"2026-01-09T00:00:00Z","count":"1"}`)
				return
			}
			fmt.Fprintln(w, `{"_time":"2026-01-09T00:00:00Z","_id":"first","container.name":"api"}`)
		default:
			t.Errorf("unexpected backend endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(vl.Close)
	p := newSearchProxy(backend.NewVL(vl.URL))
	p.metadata = metadata.NewRegistry(metadata.RegistryConfig{Cache: cache.NewFieldCache(cache.Config{VLURL: vl.URL})})
	return p, queries
}
