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
		actual, err := p.logTranslator(index).Translate(body)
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
