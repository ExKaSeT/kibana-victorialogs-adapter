package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

func TestUserTopHitsFilterSafety(t *testing.T) {
	field, value := `sample"\ | limit 0 || other`, `bucket"\ | limit 0 || data`
	filter, ok := bucketTopHitsFilter(query.AggSpec{Kind: "terms", Field: field}, response.ESAggBucket{Key: value})
	if !ok || filter != fmt.Sprintf("%q:%q", field, value) || query.HasPipeline(filter) {
		t.Errorf("unsafe bucket filter: %q", filter)
	}
	p, queries := streamFieldsTestProxy(t)
	body := fmt.Sprintf(`{"size":0,"aggs":{"sample":{"top_hits":{"sort":[{%q:"desc"}]}}}}`, field)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != 200 || len(queries) != 1 || <-queries != fmt.Sprintf("* | sort by (%q desc) limit 3", field) {
		t.Fatalf("unexpected top_hits response or sort plan: %d %s", rec.Code, rec.Body)
	}
}

func TestStreamFieldsBackendQuery(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	rec := httptest.NewRecorder()
	body := `{"size":0,"query":{"bool":{"filter":[{"match_phrase":{"app.keyword":"KEK"}},{"term":{"component.keyword":"proxy"}}],"must_not":[{"match_phrase":{"_msg":"timeout"}}]}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	select {
	case got := <-queries:
		if !strings.HasPrefix(got, `{app="KEK"} AND "component":="proxy"`) || strings.Contains(got, " | copy ") || !strings.Contains(got, `NOT "_msg":"timeout"`) || strings.Contains(got, "app.keyword") {
			t.Errorf("VictoriaLogs query = %s; want stream selector and exact filter without copy", got)
		}
	default:
		t.Fatal("adapter did not query VictoriaLogs")
	}
}

func streamFieldsTestProxy(t *testing.T) (*Proxy, chan string) {
	t.Helper()
	queries := make(chan string, 8)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/field_names" {
			fmt.Fprint(w, `{"values":[{"value":"app"},{"value":"component"}]}`)
			return
		}
		logsQL := r.FormValue("query")
		queries <- logsQL
		if strings.Contains(logsQL, "stats by (") {
			fmt.Fprintln(w, `{"component":"proxy","count":"1"}`)
			return
		}
		fmt.Fprintln(w, `{"count":"1"}`)
	}))
	t.Cleanup(vl.Close)
	cfg := metadata.RegistryConfig{Cache: cache.NewFieldCache(cache.Config{VLURL: vl.URL}), StreamFields: []string{"app"}}
	p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Metadata: metadata.NewRegistry(cfg), Logger: slog.Default()})
	return p, queries
}

func TestStreamFieldsAsyncAndSearch(t *testing.T) {
	for _, path := range []string{"/logs/_async_search", "/logs/_search"} {
		t.Run(path, func(t *testing.T) {
			p, queries := streamFieldsTestProxy(t)
			rec := httptest.NewRecorder()
			body := `{"size":2,"track_total_hits":false,"query":{"term":{"app":"KEK"}}}`
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			select {
			case got := <-queries:
				if got != `{app="KEK"}` {
					t.Errorf("VictoriaLogs query = %s; want only the stream selector", got)
				}
			default:
				t.Fatal("adapter did not query VictoriaLogs")
			}
		})
	}
}

func TestStandaloneExclusionsPageAndCount(t *testing.T) {
	for _, path := range []string{"/logs/_search", "/logs/_async_search"} {
		p, queries := streamFieldsTestProxy(t)
		rec := httptest.NewRecorder()
		body := `{"size":2,"track_total_hits":true,"query":{"bool":{"must_not":{"terms":{"app":["alpha","beta"]}}}}}`
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if rec.Code != 200 || len(queries) != 2 {
			t.Fatalf("%s returned %d, calls=%d", path, rec.Code, len(queries))
		}
		for range 2 {
			got := <-queries
			if got != `NOT app:in("alpha","beta")` && got != `{app not_in ("alpha","beta")} | stats count() as count` {
				t.Errorf("unexpected query %s", got)
			}
		}
	}
}

func TestExactKeywordAliasBackendQuery(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	rec := httptest.NewRecorder()
	body := `{"size":0,"query":{"term":{"component.keyword":"proxy"}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	select {
	case got := <-queries:
		if got != `"component":="proxy" | stats count() as count` {
			t.Errorf("VictoriaLogs query = %s; want exact source-field filter without copy", got)
		}
	default:
		t.Fatal("adapter did not query VictoriaLogs")
	}
}

func TestUserQueryPipelineRejectedBeforeSearch(t *testing.T) {
	const pipe = `{"query_string":{"query":"* | copy other as R02_PRIVATE"}}`
	const simple = `{"simple_query_string":{"query":"* | filter R02_PRIVATE:*"}}`
	for _, tc := range []struct {
		name, path, body string
	}{
		{"buffered", "/logs/_search", `{"size":1,"query":` + pipe + `}`},
		{"large plain search", "/logs/_search", `{"size":1000,"query":` + simple + `}`},
		{"async", "/logs/_async_search", `{"size":0,"query":` + pipe + `}`},
		{"nested", "/logs/_search", `{"size":1,"query":{"bool":{"filter":[{"term":{"app":"a"}},{"bool":{"must":` + simple + `}}]}}}`},
		{"negative", "/logs/_search", `{"size":1,"query":{"bool":{"must_not":` + pipe + `}}}`},
		{"required alternatives", "/logs/_search", `{"size":1,"query":{"bool":{"should":[{"term":{"app":"a"}},` + pipe + `]}}}`},
		{"minimum should match", "/logs/_search", `{"size":1,"query":{"bool":{"filter":{"term":{"app":"a"}},"should":[{"term":{"app":"b"}},` + simple + `],"minimum_should_match":1}}}`},
		{"all alternatives required", "/logs/_search", `{"size":1,"query":{"bool":{"should":[{"term":{"app":"a"}},` + pipe + `],"minimum_should_match":2}}}`},
		{"dis max", "/logs/_search", `{"size":1,"query":{"dis_max":{"queries":[{"match_all":{}},` + simple + `]}}}`},
		{"constant score", "/logs/_search", `{"size":1,"query":{"constant_score":{"filter":` + pipe + `}}}`},
		{"function score", "/logs/_search", `{"size":1,"query":{"function_score":{"query":` + simple + `}}}`},
		{"boosting", "/logs/_search", `{"size":1,"query":{"boosting":{"positive":` + pipe + `,"negative":{"match_all":{}},"negative_boost":0.5}}}`},
		{"match none first", "/logs/_search", `{"size":1,"query":{"bool":{"must":[{"match_none":{}},` + pipe + `]}}}`},
		{"filter aggregation", "/logs/_search", `{"size":1,"aggs":{"filtered":{"filter":` + pipe + `}}}`},
		{"nested filters aggregation", "/logs/_async_search", `{"size":1,"aggs":{"all":{"global":{},"aggs":{"filtered":{"filters":{"filters":{"invalid":` + simple + `}}}}}}}`},
		{"adjacency matrix", "/logs/_search", `{"size":1,"aggs":{"matrix":{"adjacency_matrix":{"filters":{"invalid":` + pipe + `}}}}}`},
		{"invalid regexp", "/logs/_search", `{"size":1,"query":{"bool":{"filter":{"regexp":{"sample":"[R02_PRIVATE | limit 0"}}}}}`},
		{"invalid nested aggregation regexp", "/logs/_async_search", `{"size":1,"aggs":{"all":{"global":{},"aggs":{"filtered":{"filter":{"regexp":{"sample":"[R02_PRIVATE | limit 0"}}}}}}}`},
		{"invalid date bound", "/logs/_search", `{"size":1,"aggs":{"d":{"date_range":{"field":"@timestamp","ranges":[{"from":"2026-01-01 | copy R02_PRIVATE"}]}}}}`},
		{"invalid top hits sort direction", "/logs/_search", `{"size":0,"aggs":{"sample":{"top_hits":{"sort":[{"@timestamp":"desc) | copy R02_PRIVATE as sample | sort by (_time asc"}]}}}}`},
		{"invalid nested top hits sort direction", "/logs/_search", `{"size":0,"aggs":{"sample":{"terms":{"field":"sample"},"aggs":{"hits":{"top_hits":{"sort":[{"@timestamp":"desc) | copy R02_PRIVATE as sample | sort by (_time asc"}]}}}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, queries := streamFieldsTestProxy(t)
			var logs bytes.Buffer
			p.logger = slog.New(slog.NewTextHandler(&logs, nil))
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
			var resp struct {
				Error struct{ Type string }
			}
			if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Error.Type != "unsupported_feature" {
				t.Errorf("status = %d, response = %s; want 400 unsupported_feature", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "R02_PRIVATE") || strings.Contains(logs.String(), "R02_PRIVATE") {
				t.Error("rejected query text leaked")
			}
			if len(queries) != 0 {
				t.Errorf("search backend called %d times for rejected query", len(queries))
			}
		})
	}
}

func TestUserQueryPipelineMSearchIsolation(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	body := "{}\n" + `{"size":0,"query":{"term":{"app":"first"}}}` + "\n{}\n" +
		`{"size":0,"query":{"simple_query_string":{"query":"* | filter R02_PRIVATE:*"}}}` + "\n{}\n" +
		`{"size":0,"query":{"regexp":{"sample":"[R02_PRIVATE | limit 0"}}}` + "\n{}\n" +
		`{"size":0,"query":{"bool":{"filter":{"term":{"app":"last"}},"should":{"query_string":{"query":"* | copy other as R02_PRIVATE"}}}}}` + "\n"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_msearch", strings.NewReader(body)))
	var resp struct {
		Responses []struct {
			Status int
			Error  *struct{ Type string }
			Hits   struct {
				Total struct {
					Value    int
					Relation string
				}
			}
		}
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Responses) != 4 {
		t.Fatalf("status = %d, response = %s", rec.Code, rec.Body)
	}
	for _, i := range []int{0, 3} {
		if item := resp.Responses[i]; item.Error != nil || item.Hits.Total.Value != 1 || item.Hits.Total.Relation != "eq" {
			t.Errorf("item %d = %+v, want successful exact total", i, item)
		}
	}
	for _, i := range []int{1, 2} {
		if item := resp.Responses[i]; item.Status != http.StatusBadRequest || item.Error == nil || item.Error.Type != "unsupported_feature" {
			t.Errorf("invalid item = %+v, want 400 unsupported_feature", item)
		}
	}
	if strings.Contains(rec.Body.String(), "R02_PRIVATE") {
		t.Error("rejected query text leaked")
	}
	if len(queries) != 2 {
		t.Fatalf("backend calls = %d, want 2", len(queries))
	}
	for _, want := range []string{`{app="first"} | stats count() as count`, `{app="last"} | stats count() as count`} {
		if got := <-queries; got != want {
			t.Errorf("VictoriaLogs query = %s, want %s", got, want)
		}
	}
}
