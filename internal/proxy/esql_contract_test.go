package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestESQLCompletedAsyncReturnsTableAtTopLevel(t *testing.T) {
	p := newSearchProxy(&sizeVL{hits: []string{`{"event_id":"one"}`}})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_query/async?drop_null_columns", strings.NewReader(
		`{"query":"FROM logs | KEEP event_id","wait_for_completion_timeout":"5s","keep_on_completion":false}`,
	))
	p.ServeHTTP(rec, req)
	var got struct {
		IsRunning  *bool `json:"is_running"`
		Columns    []esqlColumn
		AllColumns []esqlColumn `json:"all_columns"`
		Values     [][]string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got.IsRunning == nil || *got.IsRunning || len(got.Columns) != 1 || len(got.AllColumns) != 1 ||
		len(got.Values) != 1 || len(got.Values[0]) != 1 || got.Values[0][0] != "one" {
		t.Fatalf("unexpected async table: %d %s", rec.Code, rec.Body.String())
	}
}

func TestESQLMalformedLimitReturnsParsingError(t *testing.T) {
	vl := &sizeVL{}
	p := newSearchProxy(vl)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_query/async", strings.NewReader(`{"query":"FROM logs | LIMIT 10*"}`))
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "parsing_exception") ||
		!strings.Contains(rec.Body.String(), "extraneous input '*'") || len(vl.queries) != 0 {
		t.Fatalf("unexpected response: %d %s, VictoriaLogs calls %v", rec.Code, rec.Body.String(), vl.queries)
	}
}

func TestESQLLimitZeroReturnsMappedSchemaWithoutReadingRows(t *testing.T) {
	vl := &sizeVL{}
	p := newSearchProxy(vl)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_query/async?drop_null_columns", strings.NewReader(
		`{"query":"FROM logs | LIMIT 0 | KEEP @timestamp"}`,
	))
	p.ServeHTTP(rec, req)
	var got struct {
		AllColumns []esqlColumn `json:"all_columns"`
		Values     [][]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(got.AllColumns) != 1 || got.AllColumns[0] != (esqlColumn{"@timestamp", "datetime"}) ||
		got.Values == nil || len(got.Values) != 0 || len(vl.queries) != 0 {
		t.Fatalf("unexpected schema response: %d %s, VictoriaLogs calls %v", rec.Code, rec.Body.String(), vl.queries)
	}
}

func TestESQLPipelinePreservesOrderAndBindsNamedDates(t *testing.T) {
	stages, _, err := parseESQLSource(`FROM flights | SORT timestamp | LIMIT 10
		| WHERE timestamp >= ?begin AND fixture == "flights|test"
		| EVAL bucket = DATE_TRUNC(24 hours, timestamp)
		| STATS results = count(*) BY bucket | SORT bucket`)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := compileESQL(stages, "*", map[string]string{"timestamp": "date"}, map[string]any{"begin": "2018-04-10T00:00:00.000Z"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `* | sort by (timestamp asc) limit 10 | filter ((timestamp:*) AND (timestamp:>="2018-04-10T00:00:00")) AND (fixture:"flights|test") | stats by (timestamp:24h) count() as results | rename timestamp as bucket | sort by (bucket asc) limit 1000`
	if got := strings.Join(plan.pipes, " | "); got != want {
		t.Fatalf("query = %s\nwant  = %s", got, want)
	}
}

func TestESQLAutocompleteCanReadIndexModes(t *testing.T) {
	p := newSearchProxy(&sizeVL{})
	for _, path := range []string{"/_settings/index.hidden,index.mode?flat_settings=true", "//_alias"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
			t.Fatalf("unexpected metadata for %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestESQLMatchWithColdFieldCacheUsesWholeTerms(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_query", strings.NewReader(
		`{"query":"FROM logs | STATS SUM(value)","filter":{"bool":{"filter":[{"match":{"test":"value12"}}]}}}`,
	))
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(vl.queries) != 1 || !strings.Contains(vl.queries[0], `"test":i("value12")`) {
		t.Fatalf("unexpected response: %d %s, VictoriaLogs calls %v", rec.Code, rec.Body.String(), vl.queries)
	}
}
