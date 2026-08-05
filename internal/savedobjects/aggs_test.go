package savedobjects

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func taskRec(id, taskType, status, interval, runAt string) Record {
	task := map[string]any{"taskType": taskType, "status": status, "runAt": runAt}
	if interval != "" {
		task["schedule"] = map[string]any{"interval": interval}
	}
	src, _ := json.Marshal(map[string]any{"type": "task", "task": task})
	return Record{ID: id, Source: src}
}

func bucketByKey(agg any, key string) map[string]any {
	for _, b := range agg.(map[string]any)["buckets"].([]any) {
		bm := b.(map[string]any)
		if bm["key"] == key {
			return bm
		}
	}
	return nil
}

// TestAggregations_Workload mirrors the taskManager WorkloadAggregator query:
// nested terms, terms, missing, and filter+range over nested fields.
func TestAggregations_Workload(t *testing.T) {
	recs := []Record{
		taskRec("1", "alerting", "idle", "1m", "2020-01-01T00:00:00Z"),
		taskRec("2", "alerting", "idle", "1m", "2020-01-01T00:00:00Z"),
		taskRec("3", "reporting", "running", "5m", "2020-01-01T00:00:00Z"),
		taskRec("4", "telemetry", "idle", "", "2020-01-01T00:00:00Z"),
	}
	aggs := map[string]json.RawMessage{
		"taskType":          json.RawMessage(`{"terms":{"field":"task.taskType","size":10},"aggs":{"status":{"terms":{"field":"task.status"}}}}`),
		"schedule":          json.RawMessage(`{"terms":{"field":"task.schedule.interval","size":10}}`),
		"nonRecurringTasks": json.RawMessage(`{"missing":{"field":"task.schedule.interval"}}`),
		"idleTasks":         json.RawMessage(`{"filter":{"term":{"task.status":"idle"}},"aggs":{"overdue":{"filter":{"range":{"task.runAt":{"lt":"now"}}}}}}`),
	}
	out := computeAggregations(aggs, recs)

	alerting := bucketByKey(out["taskType"], "alerting")
	if alerting == nil || alerting["doc_count"].(int) != 2 {
		t.Fatalf("taskType[alerting] = %v, want doc_count 2", alerting)
	}
	if st := bucketByKey(alerting["status"], "idle"); st == nil || st["doc_count"].(int) != 2 {
		t.Errorf("alerting.status[idle] = %v, want 2", st)
	}
	if s := bucketByKey(out["schedule"], "1m"); s == nil || s["doc_count"].(int) != 2 {
		t.Errorf("schedule[1m] = %v, want 2", s)
	}
	if dc := out["nonRecurringTasks"].(map[string]any)["doc_count"].(int); dc != 1 {
		t.Errorf("nonRecurringTasks.doc_count = %d, want 1 (telemetry has no interval)", dc)
	}
	idle := out["idleTasks"].(map[string]any)
	if idle["doc_count"].(int) != 3 {
		t.Errorf("idleTasks.doc_count = %v, want 3", idle["doc_count"])
	}
	if od := idle["overdue"].(map[string]any)["doc_count"].(int); od != 3 {
		t.Errorf("idleTasks.overdue.doc_count = %d, want 3 (all runAt in the past)", od)
	}
}

// TestAggregations_Histogram covers the overdueBySeconds runtime field and the
// numeric histogram (past tasks are overdue by a positive number of seconds).
func TestAggregations_Histogram(t *testing.T) {
	recs := []Record{taskRec("1", "a", "idle", "1m", "2020-01-01T00:00:00Z")}
	out := computeAggregations(map[string]json.RawMessage{
		"byTaskType": json.RawMessage(`{"terms":{"field":"task.taskType"},"aggs":{"overdue":{"histogram":{"field":"overdueBySeconds","interval":10,"min_doc_count":1}}}}`),
	}, recs)
	bt := bucketByKey(out["byTaskType"], "a")
	if bt == nil {
		t.Fatal("missing byTaskType bucket")
	}
	if len(bt["overdue"].(map[string]any)["buckets"].([]any)) == 0 {
		t.Error("expected overdueBySeconds histogram to have a bucket for a past task")
	}
}

func TestCompileRange_And_Exists(t *testing.T) {
	recs := []Record{
		taskRec("future", "a", "idle", "1m", "2999-01-01T00:00:00Z"),
		taskRec("past", "a", "idle", "1m", "2000-01-01T00:00:00Z"),
	}
	// range: runAt < now -> only the past task
	m, err := compileQuery(map[string]any{"range": map[string]any{"task.runAt": map[string]any{"lt": "now"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := 0
	for _, r := range recs {
		if m(r) {
			got++
		}
	}
	if got != 1 {
		t.Errorf("range runAt<now matched %d, want 1", got)
	}
	// exists on a nested field present in both
	ex, _ := compileQuery(map[string]any{"exists": map[string]any{"field": "task.status"}})
	if !ex(recs[0]) {
		t.Error("exists task.status should match")
	}
	if ne, _ := compileQuery(map[string]any{"exists": map[string]any{"field": "task.nope"}}); ne(recs[0]) {
		t.Error("exists task.nope should not match")
	}
}

func TestSearchAfter_Paginates(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana", ""))
	for _, id := range []string{"a", "b", "c"} {
		mustOK(t, req(t, h, http.MethodPut, "/.kibana/_doc/"+id, `{"type":"x"}`))
	}
	page1 := req(t, h, http.MethodPost, "/.kibana/_search", `{"size":2,"query":{"match_all":{}}}`)
	ids1 := hitIDs(t, page1)
	if len(ids1) != 2 || ids1[0] != "a" {
		t.Fatalf("page1 ids = %v, want [a b]", ids1)
	}
	page2 := req(t, h, http.MethodPost, "/.kibana/_search", `{"size":2,"query":{"match_all":{}},"search_after":["b"]}`)
	ids2 := hitIDs(t, page2)
	if len(ids2) != 1 || ids2[0] != "c" {
		t.Fatalf("page2 (search_after b) ids = %v, want [c]", ids2)
	}
}

func TestBulkUpdate_And_DeepMerge(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana", ""))
	mustOK(t, req(t, h, http.MethodPut, "/.kibana/_doc/t1", `{"type":"task","task":{"status":"idle","taskType":"x"}}`))

	// bulk update only task.status; deep-merge must keep task.taskType.
	bulk := `{"update":{"_index":".kibana","_id":"t1"}}` + "\n" + `{"doc":{"task":{"status":"claiming"}}}` + "\n"
	mustOK(t, req(t, h, http.MethodPost, "/_bulk", bulk))

	got := req(t, h, http.MethodGet, "/.kibana/_doc/t1", "")
	var doc struct {
		Source struct {
			Task struct{ Status, TaskType string } `json:"task"`
		} `json:"_source"`
	}
	_ = json.Unmarshal(got.Body.Bytes(), &doc)
	if doc.Source.Task.Status != "claiming" || doc.Source.Task.TaskType != "x" {
		t.Fatalf("after bulk update: status=%q taskType=%q, want claiming/x (deep merge)", doc.Source.Task.Status, doc.Source.Task.TaskType)
	}
}

func TestMappingMerge_KeepsPropertiesAndMeta(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_001", `{"mappings":{"properties":{"a":{"type":"keyword"}}}}`))
	// migration PUTs _meta separately; must not wipe properties.
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_001/_mapping", `{"_meta":{"version":"8.17.0"}}`))

	got := req(t, h, http.MethodGet, "/.kibana_001/_mapping", "")
	m := got.Body.String()
	if !strings.Contains(m, `"properties"`) || !strings.Contains(m, `"a"`) || !strings.Contains(m, `"_meta"`) {
		t.Fatalf("merged mapping lost data: %s", m)
	}
}

func numRec(id string, n float64, ts string) Record {
	src, _ := json.Marshal(map[string]any{"val": n, "ts": ts})
	return Record{ID: id, Source: src}
}

func TestAggregations_MetricsRangesHistogram(t *testing.T) {
	recs := []Record{
		numRec("1", 10, "2026-01-01T00:00:00Z"),
		numRec("2", 20, "2026-01-01T00:30:00Z"),
		numRec("3", 30, "2026-01-02T00:00:00Z"),
	}
	out := computeAggregations(map[string]json.RawMessage{
		"cnt":    json.RawMessage(`{"value_count":{"field":"val"}}`),
		"card":   json.RawMessage(`{"cardinality":{"field":"val"}}`),
		"mx":     json.RawMessage(`{"max":{"field":"val"}}`),
		"mn":     json.RawMessage(`{"min":{"field":"val"}}`),
		"av":     json.RawMessage(`{"avg":{"field":"val"}}`),
		"sm":     json.RawMessage(`{"sum":{"field":"val"}}`),
		"byDay":  json.RawMessage(`{"date_histogram":{"field":"ts","fixed_interval":"1d"}}`),
		"ranges": json.RawMessage(`{"range":{"field":"val","ranges":[{"to":15},{"from":15,"to":25},{"from":25}]}}`),
		"named":  json.RawMessage(`{"filters":{"filters":{"big":{"range":{"val":{"gte":20}}}}}}`),
	}, recs)

	val := func(k string) any { return out[k].(map[string]any)["value"] }
	if val("cnt").(int) != 3 || val("card").(int) != 3 {
		t.Errorf("value_count=%v cardinality=%v want 3/3", val("cnt"), val("card"))
	}
	if val("mx").(float64) != 30 || val("mn").(float64) != 10 || val("sm").(float64) != 60 || val("av").(float64) != 20 {
		t.Errorf("metrics max=%v min=%v sum=%v avg=%v", val("mx"), val("mn"), val("sm"), val("av"))
	}
	if days := len(out["byDay"].(map[string]any)["buckets"].([]any)); days != 2 {
		t.Errorf("date_histogram buckets=%d want 2", days)
	}
	rb := out["ranges"].(map[string]any)["buckets"].([]any)
	if len(rb) != 3 || rb[0].(map[string]any)["doc_count"].(int) != 1 {
		t.Errorf("range buckets=%v", rb)
	}
	if dc := out["named"].(map[string]any)["buckets"].(map[string]any)["big"].(map[string]any)["doc_count"].(int); dc != 2 {
		t.Errorf("filters[big].doc_count=%d want 2", dc)
	}
}

func TestMget(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana", ""))
	mustOK(t, req(t, h, http.MethodPut, "/.kibana/_doc/a", `{"v":1}`))
	rr := req(t, h, http.MethodPost, "/_mget", `{"docs":[{"_index":".kibana","_id":"a"},{"_index":".kibana","_id":"missing"}]}`)
	mustOK(t, rr)
	var out struct {
		Docs []struct {
			ID    string `json:"_id"`
			Found bool   `json:"found"`
		} `json:"docs"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if len(out.Docs) != 2 || !out.Docs[0].Found || out.Docs[1].Found {
		t.Fatalf("mget docs = %+v, want a found / missing not found", out.Docs)
	}
}

func hitIDs(t *testing.T, rr *httptest.ResponseRecorder) []string {
	t.Helper()
	var out struct {
		Hits struct {
			Hits []struct {
				ID string `json:"_id"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode hits: %v (%s)", err, rr.Body.String())
	}
	ids := make([]string, len(out.Hits.Hits))
	for i, h := range out.Hits.Hits {
		ids[i] = h.ID
	}
	return ids
}

// --- migration / clone / reindex / pit / tasks ---

func newTestHandler(t *testing.T) *Handler {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return NewHandler(s)
}

func req(t *testing.T, h *Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func mustOK(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rr.Code, rr.Body.String())
	}
}

func total(t *testing.T, rr *httptest.ResponseRecorder) int {
	t.Helper()
	var out struct {
		Total int `json:"total"`
		Hits  struct {
			Total struct {
				Value int `json:"value"`
			} `json:"total"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rr.Body.String())
	}
	if out.Total > 0 {
		return out.Total
	}
	return out.Hits.Total.Value
}

// TestMigration_GetIndicesAndAliases covers the INIT (multi-index GET -> {}),
// CREATE_NEW_TARGET (PUT with mappings/aliases) and alias-resolved writes that
// let a fresh Kibana migrate against the BoltDB store.
func TestMigration_GetIndicesAndAliases(t *testing.T) {
	h := newTestHandler(t)

	// INIT: nothing exists yet -> {}
	if rr := req(t, h, http.MethodGet, "/.kibana,.kibana_8.17.0", ""); rr.Code != 200 || strings.TrimSpace(rr.Body.String()) != "{}" {
		t.Fatalf("empty get-indices: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// CREATE_NEW_TARGET with mappings + alias
	create := `{"mappings":{"properties":{"type":{"type":"keyword"}}},"aliases":{".kibana":{}}}`
	if rr := req(t, h, http.MethodPut, "/.kibana_8.17.0_001", create); rr.Code != 200 {
		t.Fatalf("create target: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// get-index now echoes the stored mapping and alias
	rr := req(t, h, http.MethodGet, "/.kibana_8.17.0_001", "")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `".kibana"`) || !strings.Contains(rr.Body.String(), "properties") {
		t.Fatalf("get-index: code=%d body=%s", rr.Code, rr.Body.String())
	}

	// alias resolves on writes: write via .kibana lands in the concrete index
	if rr := req(t, h, http.MethodPut, "/.kibana/_doc/cfg:1", `{"type":"config"}`); rr.Code != 200 {
		t.Fatalf("write via alias: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if rr := req(t, h, http.MethodGet, "/.kibana_8.17.0_001/_doc/cfg:1", ""); rr.Code != 200 {
		t.Fatalf("read concrete index: code=%d body=%s", rr.Code, rr.Body.String())
	}
}

// TestMigration_BlockCloneReindex covers SET_TEMP_WRITE_BLOCK, CLONE_TEMP_TO_TARGET
// and reindex document copying.
func TestMigration_BlockCloneReindex(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_temp", ""))
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_temp/_doc/a", `{"k":1}`))

	mustOK(t, req(t, h, http.MethodPut, "/.kibana_temp/_block/write", ""))

	if rr := req(t, h, http.MethodPost, "/.kibana_temp/_clone/.kibana_target", `{"aliases":{".kibana":{}}}`); rr.Code != 200 {
		t.Fatalf("clone: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if rr := req(t, h, http.MethodGet, "/.kibana_target/_doc/a", ""); rr.Code != 200 {
		t.Fatalf("clone did not copy docs: code=%d", rr.Code)
	}

	mustOK(t, req(t, h, http.MethodPut, "/.kibana_src", ""))
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_src/_doc/x", `{"k":2}`))
	rr := req(t, h, http.MethodPost, "/_reindex", `{"source":{"index":".kibana_src"},"dest":{"index":".kibana_dst"}}`)
	if rr.Code != 200 || total(t, rr) != 1 {
		t.Fatalf("reindex: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if rr := req(t, h, http.MethodGet, "/.kibana_dst/_doc/x", ""); rr.Code != 200 {
		t.Fatalf("reindex did not copy docs: code=%d", rr.Code)
	}
}

// TestMigration_PITAndTasks covers OUTDATED_DOCUMENTS (pit open/search/close) and
// the update_by_query + tasks polling used to pick up mapping changes.
func TestMigration_PITAndTasks(t *testing.T) {
	h := newTestHandler(t)
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_8.17.0_001", ""))
	mustOK(t, req(t, h, http.MethodPut, "/.kibana_8.17.0_001/_doc/d1", `{"type":"dashboard"}`))

	pit := req(t, h, http.MethodPost, "/.kibana_8.17.0_001/_pit", "")
	mustOK(t, pit)
	var pitResp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(pit.Body.Bytes(), &pitResp); err != nil || pitResp.ID == "" {
		t.Fatalf("pit id missing: %s", pit.Body.String())
	}

	search := req(t, h, http.MethodPost, "/_search", `{"pit":{"id":"`+pitResp.ID+`"},"query":{"match_all":{}}}`)
	if search.Code != 200 || total(t, search) != 1 {
		t.Fatalf("pit search: code=%d body=%s", search.Code, search.Body.String())
	}
	mustOK(t, req(t, h, http.MethodDelete, "/_pit", `{"id":"`+pitResp.ID+`"}`))

	task := req(t, h, http.MethodPost, "/.kibana_8.17.0_001/_update_by_query?wait_for_completion=false", "")
	mustOK(t, task)
	if !strings.Contains(task.Body.String(), `"task"`) {
		t.Fatalf("update_by_query should return a task: %s", task.Body.String())
	}
	status := req(t, h, http.MethodGet, "/_tasks/task:.kibana_8.17.0_001", "")
	if status.Code != 200 || !strings.Contains(status.Body.String(), `"completed":true`) {
		t.Fatalf("task status: code=%d body=%s", status.Code, status.Body.String())
	}
}
