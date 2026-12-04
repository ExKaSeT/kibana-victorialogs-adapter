package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVirtualKeywordBackendQuery(t *testing.T) {
	for _, tc := range []struct {
		name, body, match, want string
	}{
		{"top values", `{"size":0,"track_total_hits":false,"aggs":{"sample":{"sampler":{"shard_size":500},"aggs":{"top":{"terms":{"field":"component.keyword"}}}}}}`, "stats by", `stats by (component)`},
		{"exists", `{"size":0,"query":{"exists":{"field":"component.keyword"}}}`, "stats count", `"component":*`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, queries := streamFieldsTestProxy(t)
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(tc.body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			close(queries)
			for got := range queries {
				if !strings.Contains(got, tc.match) {
					continue
				}
				if !strings.Contains(got, tc.want) || strings.Contains(got, "component.keyword") || strings.Contains(got, " | copy ") || strings.Contains(got, " | delete ") {
					t.Errorf("VictoriaLogs query = %s; want %s without materialization", got, tc.want)
				}
				return
			}
			t.Fatalf("no VictoriaLogs query matching %q", tc.match)
		})
	}
}

func TestVirtualKeywordSharedGroupColumns(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	rec := httptest.NewRecorder()
	body := `{"size":0,"track_total_hits":false,"query":{"term":{"app.keyword":"KEK"}},"aggs":{
		"compound":{"multi_terms":{"terms":[{"field":"component"},{"field":"component.keyword"}]}},
		"cursor":{"composite":{"sources":[{"parent":{"terms":{"field":"component"}}},{"alias":{"terms":{"field":"component.keyword"}}}]}},
		"parent":{"terms":{"field":"component"},"aggs":{"child":{"terms":{"field":"component.keyword"}}}}
	}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	close(queries)
	count := 0
	for got := range queries {
		count++
		if !strings.HasPrefix(got, `{app="KEK"} | stats by (`) ||
			!strings.Contains(got, `by (component)`) && !strings.Contains(got, `by ("component")`) {
			t.Errorf("VictoriaLogs query = %s; want one source column under the stream selector", got)
		}
	}
	if count != 4 {
		t.Fatalf("backend query count = %d, want four logical paths", count)
	}
	var result struct {
		Aggregations map[string]json.RawMessage
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"compound": `"key":["proxy","proxy"]`,
		"cursor":   `"key":{"alias":"proxy","parent":"proxy"}`,
		"parent":   `"child":{"buckets":[{"doc_count":1,"key":"proxy"}]`,
	}
	for name, bucket := range want {
		if got := string(result.Aggregations[name]); !strings.Contains(got, bucket) || !strings.Contains(got, `"doc_count":1`) {
			t.Errorf("aggregation %s = %s; want %s and count 1", name, got, bucket)
		}
	}
}
