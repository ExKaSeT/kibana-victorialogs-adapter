package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/savedobjects"
)

func TestLogMappingRejectsIgnoreAbove(t *testing.T) {
	p, _ := newTestProxy(t)
	for _, request := range []struct{ path, body, field string }{
		{"/logs-a", `{"mappings":{"properties":{"env":{"type":"keyword","ignore_above":12}}}}`, "env"},
		{"/logs-b/_mapping", `{"properties":{"env":{"fields":{"keyword":{"type":"keyword","ignore_above":0}}}}}`, "env.keyword"},
		{"/logs-c", `{"mappings":{"dynamic_templates":[{"strings":{"mapping":{"type":"keyword","ignore_above":256}}}]}}`, "dynamic_templates.strings"},
	} {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, request.path, strings.NewReader(request.body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "ignore_above") || !strings.Contains(rec.Body.String(), request.field) {
			t.Errorf("%s = %d: %s", request.path, rec.Code, rec.Body)
		}
	}
	if len(p.savedobjects.Store.IndexMappings()) != 0 {
		t.Error("invalid mapping was persisted")
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/logs-valid", strings.NewReader(`{"mappings":{"properties":{"ignore_above":{"type":"keyword"}}}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("field with that name = %d: %s", rec.Code, rec.Body)
	}
}

func TestHistoricalLogMappingIgnoresKeywordLimitAndReadsRawDefinition(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	storeProxy, _ := newTestProxy(t)
	p.savedobjects = storeProxy.savedobjects
	p.metadata = metadata.NewRegistry(metadata.RegistryConfig{IndexMappings: p.savedobjects.Store.IndexMappings})
	const index = "preexisting"
	mapping := json.RawMessage(`{"properties":{"env":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":2}}}}}`)
	if err := p.savedobjects.Store.SetIndexMeta(index, savedobjects.IndexMeta{Mappings: mapping}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+index+"/_mapping", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ignore_above":2`) {
		t.Fatalf("mapping = %d: %s", rec.Code, rec.Body)
	}

	value := strconv.Quote(strings.Repeat("长🙂", 140))
	rec = httptest.NewRecorder()
	body := `{"size":0,"query":{"match_phrase":{"env.keyword":` + value + `}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/"+index+"/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d: %s", rec.Code, rec.Body)
	}
	select {
	case got := <-queries:
		if want := `"env":=` + value + ` | stats count() as count`; got != want {
			t.Errorf("VictoriaLogs query = %s; want %s", got, want)
		}
	default:
		t.Fatal("adapter did not query VictoriaLogs")
	}
}
