package proxy

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

func TestLegacyScrollRejected(t *testing.T) {
	for _, multi := range []bool{false, true} {
		p, _ := newTestProxy(t)
		vl := &tenantVL{}
		p.vl = vl
		a := tenant.Tenant{AccountID: 1}
		rules := []tenant.Rule{{Pattern: "a*", Tenant: a}}
		if multi {
			rules = append(rules, tenant.Rule{Pattern: "b*", Tenant: tenant.Tenant{AccountID: 2}})
		}
		p.tenants = tenant.NewResolver(rules)
		var logs bytes.Buffer
		p.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		handler := AccessLog(p.logger)(p)
		for _, tc := range []struct{ method, path, body string }{
			{"POST", "/a*/_search?scroll=1m", `{"query":{"match_none":{}}}`},
			{"POST", "/a*/_search?scroll=", `{}`},
			{"GET", "/a*/_search?scroll=1m", ""},
			{"POST", "/b*/_search?scroll=1m", `{"sort":["@timestamp","_doc"]}`},
			{"POST", "/a*/_async_search?scroll=1m", `{}`},
			{"POST", "/a*/_search", `{"scroll":null,"query":{"match_none":{}}}`},
			{"POST", "/a*/_msearch?scroll=1m", "{}\n{}\n"},
			{"POST", "/_msearch?scroll=1m", "{}\n{}\n"},
			{"POST", "/_search?scroll=1m", `{}`},
			{"POST", "/_search/scroll", `{"scroll_id":"PRIVATE_SCROLL"}`},
			{"GET", "/_search/scroll?scroll_id=PRIVATE_SCROLL", ""},
			{"DELETE", "/_search/scroll", `{"scroll_id":["PRIVATE_SCROLL"]}`},
			{"DELETE", "/_search/scroll/PRIVATE_SCROLL", ""},
			{"DELETE", "/_search/scroll/_all", ""},
			{"POST", "/a*/_search/scroll", `{"scroll_id":"PRIVATE_SCROLL"}`},
			{"POST", "/b*/_search/scroll/PRIVATE_SCROLL", ""},
		} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			var out struct{ Error struct{ Type string } }
			if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Error.Type != "unsupported_feature" || strings.Contains(rec.Body.String(), "PRIVATE_SCROLL") {
				t.Errorf("%s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body)
			}
		}
		if len(vl.tenants) != 0 || strings.Contains(logs.String(), "PRIVATE_SCROLL") {
			t.Errorf("rejection made backend calls or logged identifier: calls=%d", len(vl.tenants))
		}
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/a*/_search", strings.NewReader(`{"track_total_hits":false}`)))
		if rec.Code != 200 || !slices.Equal(vl.tenants, []tenant.Tenant{a}) || strings.Contains(rec.Body.String(), "_scroll_id") {
			t.Fatalf("ordinary search: %d %s, tenants=%v", rec.Code, rec.Body, vl.tenants)
		}
	}
}

func TestLegacyScrollMSearchIsolation(t *testing.T) {
	p, _ := newTestProxy(t)
	vl := &tenantVL{}
	p.vl = vl
	a, b := tenant.Tenant{AccountID: 1}, tenant.Tenant{AccountID: 2}
	p.tenants = tenant.NewResolver([]tenant.Rule{{Pattern: "a*", Tenant: a}, {Pattern: "b*", Tenant: b}})
	body := strings.Join([]string{`{"index":"a*"}`, `{"track_total_hits":false}`, `{"index":"b*","scroll":"1m"}`, `{}`, `{"index":"a*"}`, `{"scroll":"1m","query":{"match_none":{}}}`, `{"index":"b*"}`, `{"track_total_hits":false}`, ""}, "\n")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_msearch", strings.NewReader(body)))
	var out struct {
		Responses []struct {
			Status int
			Error  struct{ Type string }
		}
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Responses) != 4 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	for _, i := range []int{1, 2} {
		if out.Responses[i].Status != 400 || out.Responses[i].Error.Type != "unsupported_feature" {
			t.Errorf("item %d: %+v", i, out.Responses[i])
		}
	}
	if out.Responses[0].Status != 0 || out.Responses[3].Status != 0 || !slices.Equal(vl.tenants, []tenant.Tenant{a, b}) {
		t.Fatalf("batch routing: %s tenants=%v", rec.Body, vl.tenants)
	}
}

func TestSavedObjectSearchWithScrollKeepsRoute(t *testing.T) {
	p, _ := newTestProxy(t)
	vl := &tenantVL{}
	p.vl = vl
	const index = "/.kibana_8.19.25_001"
	put := httptest.NewRecorder()
	p.ServeHTTP(put, httptest.NewRequest(http.MethodPut, index+"/_doc/synthetic-dashboard", strings.NewReader(`{"type":"dashboard"}`)))
	if put.Code != http.StatusCreated && put.Code != http.StatusOK {
		t.Fatalf("store saved object: %d %s", put.Code, put.Body)
	}

	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, index+"/_search?scroll=1m", strings.NewReader(`{"query":{"match_all":{}}}`)))
	var out struct {
		Hits struct {
			Hits []struct {
				ID string `json:"_id"`
			}
		}
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil ||
		len(out.Hits.Hits) != 1 || out.Hits.Hits[0].ID != "synthetic-dashboard" {
		t.Fatalf("saved-object search: %d %s", rec.Code, rec.Body)
	}
	if len(vl.tenants) != 0 || strings.Contains(rec.Body.String(), "_scroll_id") {
		t.Fatalf("saved-object search reached log backend or returned a scroll ID: calls=%d, body=%s", len(vl.tenants), rec.Body)
	}
}
