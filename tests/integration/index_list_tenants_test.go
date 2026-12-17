//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/proxy"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

type tenantListResult struct {
	Status       int
	Error        struct{ Type string }
	Hits         response.ESHits
	Aggregations map[string]struct{ Buckets []response.ESAggBucket }
}

func TestVictoriaLogsIndexListTenantIsolation(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)
	runID := fmt.Sprintf("r18%d", time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute).Format(time.RFC3339)
	a, b := tenant.Tenant{AccountID: 17, ProjectID: 1}, tenant.Tenant{AccountID: 17, ProjectID: 2}
	vl := backend.NewVL(base)
	for i, selected := range []tenant.Tenant{a, b, {}} {
		count := i + 1
		var data bytes.Buffer
		for j := 0; j < count; j++ {
			_ = json.NewEncoder(&data).Encode(map[string]any{"_time": now, "_id": fmt.Sprintf("tenant%d-%d", i, j), "itest_id": runID})
		}
		req, _ := http.NewRequest(http.MethodPost, base+"/insert/jsonline?_stream_fields=itest_id", &data)
		req.Header.Set("Content-Type", "application/stream+json")
		req.Header.Set("AccountID", strconv.Itoa(selected.AccountID))
		req.Header.Set("ProjectID", strconv.Itoa(selected.ProjectID))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("ingest status %d", res.StatusCode)
		}
		ctx := tenant.NewContext(t.Context(), selected)
		for deadline := time.Now().Add(20 * time.Second); ; {
			rows, err := vl.Query(ctx, "itest_id:"+runID+" | stats count() as count", time.Time{}, time.Time{}, 0)
			if err != nil {
				t.Fatal(err)
			}
			n, err := response.ParseTotalCount(rows)
			rows.Close()
			if err == nil && n == count {
				// R16 showed that projected counts can become visible before raw rows.
				raw, err := vl.Query(ctx, "itest_id:"+runID, time.Time{}, time.Time{}, 5)
				if err != nil {
					t.Fatal(err)
				}
				hits, err := response.Format(raw, "logs")
				raw.Close()
				if err == nil && len(hits.Hits.Hits) == count {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("tenant %v not queryable", selected)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	p := proxy.New(proxy.Options{VL: vl, Translator: query.New(), Logger: slog.Default(), Tenants: tenant.NewResolver([]tenant.Rule{{Pattern: "a*", Tenant: a}, {Pattern: "b*", Tenant: b}})})
	body := fmt.Sprintf(`{"size":5,"track_total_hits":true,"query":{"term":{"itest_id":%q}},"aggs":{"minutes":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m","min_doc_count":1}}}}`, runID)
	search := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec
	}
	check := func(got tenantListResult, tenantID int) {
		t.Helper()
		count := tenantID + 1
		buckets := got.Aggregations["minutes"].Buckets
		if got.Status >= 400 || got.Hits.Total.Value != count || len(got.Hits.Hits) != count || len(buckets) != 1 || buckets[0].DocCount != int64(count) {
			t.Fatalf("tenant %d result: %+v", tenantID, got)
		}
		for _, hit := range got.Hits.Hits {
			if !strings.HasPrefix(hit.ID, fmt.Sprintf("tenant%d-", tenantID)) {
				t.Fatalf("foreign hit: %s", hit.ID)
			}
		}
	}
	rec := search("/a1,a2/_search", body)
	var result tenantListResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
		t.Fatalf("search: %s", rec.Body)
	}
	check(result, 0)
	rec = search("/b2,b1/_async_search", body)
	var envelope struct{ Response tenantListResult }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &envelope) != nil {
		t.Fatalf("async: %s", rec.Body)
	}
	check(envelope.Response, 1)
	rec = search("/a1,b1/_search", body)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "unsupported_feature") {
		t.Fatalf("mixed search: %s", rec.Body)
	}
	batch := ""
	for _, header := range []string{`{"index":["a1","a2"]}`, `{}`, `{"index":"unmapped,other"}`, `{"index":"b1,b2"}`} {
		batch += header + "\n" + body + "\n"
	}
	rec = search("/a1,b1/_msearch", batch)
	var multi struct{ Responses []tenantListResult }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &multi) != nil || len(multi.Responses) != 4 {
		t.Fatalf("batch: %s", rec.Body)
	}
	check(multi.Responses[0], 0)
	if multi.Responses[1].Status != 400 || multi.Responses[1].Error.Type != "unsupported_feature" {
		t.Fatalf("mixed item: %+v", multi.Responses[1])
	}
	check(multi.Responses[2], 2)
	check(multi.Responses[3], 1)
}
