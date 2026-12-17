package proxy

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

const tenantListSearch = `{"size":1,"track_total_hits":true,"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m","min_doc_count":1}}}}`

type tenantListResult struct {
	Status       int
	Error        struct{ Type string }
	Hits         response.ESHits
	Aggregations map[string]struct{ Buckets []response.ESAggBucket }
}

func TestIndexListTenantRouting(t *testing.T) {
	a := tenant.Tenant{AccountID: 1, ProjectID: 10}
	b := tenant.Tenant{AccountID: 1, ProjectID: 20}
	rules := tenant.NewResolver([]tenant.Rule{{Pattern: "a1", Tenant: a}, {Pattern: "a2", Tenant: a}, {Pattern: "b*", Tenant: b}, {Pattern: "zero", Tenant: tenant.Tenant{}}})
	for _, target := range []struct {
		name, indices, account, project string
		reject, noRules                 bool
	}{
		{"same", "a1,a2", "1", "10", false, false},
		{"same reversed", "a2,a1", "1", "10", false, false},
		{"different", "a1,b1", "", "", true, false},
		{"different reversed", "b1,a1", "", "", true, false},
		{"default and rule", "unmapped,a1", "", "", true, false},
		{"rule and default", "a1,unmapped", "", "", true, false},
		{"explicit default", "zero,unmapped", "0", "0", false, false},
		{"explicit default reversed", "unmapped,zero", "0", "0", false, false},
		{"unmapped", "unmapped,other", "", "", false, false},
		{"no rules", "a1,b1", "", "", false, true},
	} {
		for _, source := range []string{"search", "async", "root string", "root array", "indexed string", "indexed array", "url fallback", "empty array fallback"} {
			t.Run(target.name+"/"+source, func(t *testing.T) {
				path, body := tenantListRequest(source, target.indices)
				calls := make(chan string, 8)
				vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("AccountID") != target.account || r.Header.Get("ProjectID") != target.project {
						t.Errorf("unexpected tenant headers: %q:%q", r.Header.Get("AccountID"), r.Header.Get("ProjectID"))
					}
					q := r.FormValue("query")
					calls <- q
					switch q {
					case "* | stats count() as count":
						fmt.Fprintln(w, `{"count":"1"}`)
					case "* | stats by (_time:1m) count() as count":
						fmt.Fprintln(w, `{"_time":"2026-01-09T00:00:00Z","count":"1"}`)
					case "*":
						fmt.Fprintln(w, `{"_time":"2026-01-09T00:00:00Z","_id":"synthetic"}`)
					default:
						t.Errorf("unexpected query %q", q)
						w.WriteHeader(400)
					}
				}))
				defer vl.Close()
				resolver := rules
				if target.noRules {
					resolver = nil
				}
				p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Logger: slog.Default(), Tenants: resolver})
				rec := httptest.NewRecorder()
				p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
				got := decodeTenantListResult(t, rec, source)
				if target.reject {
					if got.Status != 400 || got.Error.Type != "unsupported_feature" || len(calls) != 0 {
						t.Errorf("expected rejected tenant list without backend calls: status=%d type=%s calls=%d", got.Status, got.Error.Type, len(calls))
					}
					return
				}
				buckets := got.Aggregations["minutes"].Buckets
				if got.Status != 200 || len(got.Hits.Hits) != 1 || got.Hits.Hits[0].Index != target.indices || got.Hits.Total.Value != 1 || len(buckets) != 1 || buckets[0].DocCount != 1 || len(calls) != 3 {
					t.Errorf("unexpected result or calls: status=%d body=%s calls=%d", got.Status, rec.Body, len(calls))
				}
			})
		}
	}
}

func tenantListRequest(source, indices string) (string, string) {
	switch source {
	case "search":
		return "/" + indices + "/_search", tenantListSearch
	case "async":
		return "/" + indices + "/_async_search", tenantListSearch
	case "url fallback":
		return "/" + indices + "/_msearch", "{}\n" + tenantListSearch + "\n"
	case "empty array fallback":
		return "/" + indices + "/_msearch", "{\"index\":[]}\n" + tenantListSearch + "\n"
	}
	path := "/_msearch"
	if strings.HasPrefix(source, "indexed") {
		path = "/unused/_msearch"
	}
	var index any = indices
	if strings.HasSuffix(source, "array") {
		index = strings.Split(indices, ",")
	}
	header, _ := json.Marshal(map[string]any{"index": index})
	return path, string(header) + "\n" + tenantListSearch + "\n"
}

func decodeTenantListResult(t *testing.T, rec *httptest.ResponseRecorder, source string) tenantListResult {
	t.Helper()
	var result tenantListResult
	if source == "search" || rec.Code != 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		result.Status = rec.Code
		return result
	}
	if source == "async" {
		var envelope struct{ Response tenantListResult }
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		result = envelope.Response
	} else {
		var batch struct{ Responses []tenantListResult }
		if err := json.Unmarshal(rec.Body.Bytes(), &batch); err != nil || len(batch.Responses) != 1 {
			t.Fatalf("invalid msearch response: %s", rec.Body)
		}
		result = batch.Responses[0]
	}
	if result.Status == 0 {
		result.Status = 200
	}
	return result
}

func TestIndexListMSearchIsolation(t *testing.T) {
	a := tenant.Tenant{AccountID: 1}
	b := tenant.Tenant{AccountID: 2}
	p, _ := newTestProxy(t)
	vl := &tenantVL{}
	p.vl = vl
	p.tenants = tenant.NewResolver([]tenant.Rule{{Pattern: "a*", Tenant: a}, {Pattern: "b*", Tenant: b}})
	body := ""
	for _, header := range []string{`{"index":"a1,a2"}`, `{}`, `{"index":["b1, b2"]}`, `{"index":[]}`, `{"index":"unmapped"}`} {
		body += header + "\n" + `{"track_total_hits":false}` + "\n"
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/a1,b1/_msearch", strings.NewReader(body)))
	var batch struct{ Responses []tenantListResult }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &batch) != nil || len(batch.Responses) != 5 {
		t.Fatalf("invalid msearch response: %s", rec.Body)
	}
	for i, item := range batch.Responses {
		if i == 1 || i == 3 {
			if item.Status != 400 || item.Error.Type != "unsupported_feature" {
				t.Errorf("item %d: %+v", i, item)
			}
		} else if item.Status != 0 {
			t.Errorf("item %d unexpectedly rejected: %+v", i, item)
		}
	}
	if !slices.Equal(vl.tenants, []tenant.Tenant{a, b, {}}) || !slices.Equal(vl.present, []bool{true, true, false}) {
		t.Fatalf("unexpected calls: %v %v", vl.tenants, vl.present)
	}
}
