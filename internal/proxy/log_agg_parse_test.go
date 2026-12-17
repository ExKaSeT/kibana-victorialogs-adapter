package proxy

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
)

func TestLogAggregationParseFailure(t *testing.T) {
	for _, definition := range []string{
		`"aggs":[]`,
		`"aggregations":"R21_PRIVATE"`,
		`"aggs":{"R21_PRIVATE":7}`,
		`"aggregations":{"R21_PRIVATE":{"terms":[]}}`,
		`"aggs":{"parent":{"terms":{"field":"sample"},"aggregations":["R21_PRIVATE"]}}`,
		`"aggs":{"parent":{"global":{},"aggs":{"R21_PRIVATE":{"avg":"R21_PRIVATE"}}}}`,
		`"aggs":{"R21_PRIVATE":{"composite":{"after":"R21_PRIVATE"}}}`,
		`"aggs":null`,
		`"aggs":{"R21_PRIVATE":null}`,
		`"aggs":{"R21_PRIVATE":{}}`,
		`"aggs":{"R21_PRIVATE":{"terms":null}}`,
		`"aggs":{"R21_PRIVATE":{"terms":{"field":"sample"},"avg":{"field":"sample"}}}`,
		`"aggs":{"parent":{"global":{},"aggs":null}}`,
		`"aggs":{"parent":{"global":{},"meta":[]}}`,
		`"aggs":{},"aggregations":[]`,
	} {
		for _, endpoint := range []string{"_search", "_async_search"} {
			t.Run(endpoint+"/"+definition, func(t *testing.T) {
				vl := &sizeVL{count: "1"}
				p := newSearchProxy(vl)
				rec := httptest.NewRecorder()
				body := `{"size":1,` + definition + `}`
				p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/"+endpoint, strings.NewReader(body)))
				if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"type":"status_exception"`) || strings.Contains(rec.Body.String(), "R21_PRIVATE") || len(vl.queries) != 0 {
					t.Errorf("status=%d body=%s backend calls=%d", rec.Code, rec.Body, len(vl.queries))
				}
			})
		}
	}
}

func TestLogAggregationParseMSearchIsolation(t *testing.T) {
	vl := &sizeVL{count: "1"}
	p := newSearchProxy(vl)
	const body = "{}\n" + `{"size":0,"aggs":{"R21_PRIVATE":{"terms":7}}}` + "\n{}\n" +
		`{"size":0,"aggs":{"sample":{"geo_bounds":{"field":"sample"}}}}` + "\n{}\n" +
		`{"size":0,"aggregations":{}}` + "\n"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_msearch", strings.NewReader(body)))
	var got struct {
		Responses []struct {
			Status int
			Error  struct{ Type string }
			Hits   json.RawMessage
		}
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Responses) != 3 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	if got.Responses[0].Status != 400 || got.Responses[0].Error.Type != "status_exception" || got.Responses[0].Hits != nil ||
		got.Responses[1].Status != 400 || got.Responses[1].Error.Type != "unsupported_feature" || got.Responses[1].Hits != nil ||
		got.Responses[2].Hits == nil || len(vl.queries) != 1 || strings.Contains(rec.Body.String(), "R21_PRIVATE") {
		t.Errorf("batch: %s, backend calls=%d", rec.Body, len(vl.queries))
	}
}

func TestLogAggregationParseBeforeColdMetadata(t *testing.T) {
	vl := &sizeVL{count: "1"}
	p := newSearchProxy(vl)
	fc := cache.NewFieldCache(cache.Config{})
	var loads atomic.Int32
	fc.SetFetchFunc(func(string) ([]cache.FieldMeta, error) {
		loads.Add(1)
		return nil, errors.New("synthetic metadata failure")
	})
	p.metadata = metadata.NewRegistry(metadata.RegistryConfig{Cache: fc})
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(`{"size":1,"aggs":[]}`)))
	if rec.Code != 400 || loads.Load() != 0 || len(vl.queries) != 0 {
		t.Errorf("response=%d %s, metadata loads=%d, backend calls=%d", rec.Code, rec.Body, loads.Load(), len(vl.queries))
	}
}
