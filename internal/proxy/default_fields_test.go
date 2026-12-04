package proxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogIndexDefaultFields(t *testing.T) {
	p, _ := newTestProxy(t)
	set := func(body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/logs/_settings", strings.NewReader(body))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("settings update: HTTP %d: %s", rec.Code, rec.Body.String())
		}
	}
	check := func(index, want string) {
		t.Helper()
		body := []byte(`{"query":{"bool":{"filter":[{"multi_match":{"query":"foo bar","type":"phrase"}}]}}}`)
		actual, err := p.logTranslator(index, nil, nil, nil).Translate(body)
		if err != nil || actual != want {
			t.Fatalf("translate %s: %q, %v, want %q", index, actual, err, want)
		}
	}
	set(`{"index.query.default_field":["message","details"]}`)
	check("logs", `("message":"foo bar" OR "details":"foo bar")`)
	check("other", `(*:"foo bar")`)
	set(`{"index.hidden":true}`)
	check("logs", `("message":"foo bar" OR "details":"foo bar")`)
	set(`{"index.query.default_field":null}`)
	check("logs", `(*:"foo bar")`)
}

func TestLogIndexDefaultKeywordBackendQuery(t *testing.T) {
	p, _ := newTestProxy(t)
	vl := &recordingVL{}
	p.vl = vl
	put := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: HTTP %d: %s", path, rec.Code, rec.Body)
		}
	}
	put("/logs-virtual", `{"mappings":{"properties":{"env":{"type":"text","fields":{"keyword":{"type":"keyword"}}}}}}`)
	put("/logs-physical", `{"mappings":{"properties":{"env":{"type":"text"},"env.keyword":{"type":"keyword"}}}}`)
	for _, tc := range []struct {
		name, index, setting, want string
	}{
		{"virtual", "logs-virtual", `"env.keyword"`, `("env":="prod")`},
		{"mixed", "logs-virtual", `["env.keyword","message"]`, `("env":="prod" OR "message":"prod")`},
		{"physical", "logs-physical", `"env.keyword"`, `("env.keyword":"prod")`},
		{"reset", "logs-virtual", "null", `(*:"prod")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put("/"+tc.index+"/_settings", `{"index.query.default_field":`+tc.setting+"}")
			vl.queries = nil
			rec := httptest.NewRecorder()
			const body = `{"size":0,"query":{"multi_match":{"query":"prod"}}}`
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/"+tc.index+"/_search", strings.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("search: HTTP %d: %s", rec.Code, rec.Body)
			}
			want := tc.want + " | stats count() as count"
			if len(vl.queries) != 1 || vl.queries[0] != want {
				t.Fatalf("VictoriaLogs queries = %q, want %q", vl.queries, want)
			}
		})
	}
}
