//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const testedKibanaVersion = "8.19.25"

// TestKibanaStack writes synthetic fixtures to the disposable Docker stack.
func TestKibanaStack(t *testing.T) {
	kibana := strings.TrimRight(os.Getenv("KIBANA_TEST_URL"), "/")
	if kibana == "" {
		t.Skip("KIBANA_TEST_URL is unset; use the Kibana test stack")
	}
	adapter := strings.TrimRight(os.Getenv("ADAPTER_TEST_URL"), "/")
	if adapter == "" {
		t.Fatal("ADAPTER_TEST_URL is required with KIBANA_TEST_URL")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	waitForKibana(t, client, kibana)
	var root struct{ Version struct{ Number string } }
	stackJSON(t, client, http.MethodGet, adapter+"/", "", &root)
	if root.Version.Number != testedKibanaVersion {
		t.Fatalf("adapter reports %q, want %s", root.Version.Number, testedKibanaVersion)
	}

	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-15*time.Minute), now.Add(time.Minute)
	runID := fmt.Sprintf("kibanaqa%d", time.Now().UnixNano())
	logs := sampleLogs(runID)
	logs = append(logs, map[string]any{
		"itest_id": runID, "_msg": "older synthetic error", "level": "error", "error_type": "OldError",
		"_time": now.Add(-time.Hour).Format(time.RFC3339),
	})
	ingestJSONLine(t, vlBaseURL(), logs)
	waitQueryable(t, vlBaseURL(), runID, len(logs))

	t.Run("filtered search and panel aggregations", func(t *testing.T) {
		checkKibanaSearch(t, client, adapter, runID, start, end)
	})
	t.Run("data view and dashboard saved objects", func(t *testing.T) {
		checkKibanaObjects(t, client, kibana, runID)
	})
	if !t.Failed() {
		t.Logf("browser fixture: data view and dashboard %s, KQL itest_id: %q and level: error", runID, runID)
		t.Logf("browser fixture UTC range: %s to %s", start.Format(time.RFC3339), end.Format(time.RFC3339))
	}
}

type stackSearch struct {
	Hits struct {
		Total struct{ Value int }
		Hits  []struct {
			Source struct {
				ErrorType string `json:"error_type"`
			} `json:"_source"`
		}
	}
	Aggregations map[string]struct {
		Buckets []struct {
			Key   any
			Count int `json:"doc_count"`
		}
	}
}

func checkKibanaSearch(t *testing.T, client *http.Client, adapter, runID string, start, end time.Time) {
	t.Helper()
	query := fmt.Sprintf(`{"size":10,"query":{"bool":{"filter":[{"term":{"itest_id":%q}},`+
		`{"term":{"level":"error"}},{"range":{"@timestamp":{"gte":%q,"lte":%q}}}]}},`+
		`"aggs":{"timeline":{"date_histogram":{"field":"@timestamp","fixed_interval":"1m"}},`+
		`"errors":{"terms":{"field":"error_type"}}}}`, runID, start.Format(time.RFC3339), end.Format(time.RFC3339))
	var result stackSearch
	stackJSON(t, client, http.MethodPost, adapter+"/logs/_search", query, &result)
	checkStackSearch(t, result)

	var multi struct{ Responses []stackSearch }
	stackJSON(t, client, http.MethodPost, adapter+"/_msearch", "{\"index\":\"logs\"}\n"+query+"\n", &multi)
	if len(multi.Responses) != 1 {
		t.Fatalf("_msearch returned %d responses, want 1", len(multi.Responses))
	}
	checkStackSearch(t, multi.Responses[0])
}

func checkStackSearch(t *testing.T, result stackSearch) {
	t.Helper()
	if result.Hits.Total.Value != 2 || len(result.Hits.Hits) != 2 {
		t.Fatalf("want two in-range errors, got %d hits of %d", len(result.Hits.Hits), result.Hits.Total.Value)
	}
	hitTypes := map[string]int{}
	for _, hit := range result.Hits.Hits {
		hitTypes[hit.Source.ErrorType]++
	}
	if hitTypes["TimeoutException"] != 1 || hitTypes["SQLException"] != 1 {
		t.Fatalf("unexpected hit types: %v", hitTypes)
	}
	total := 0
	for _, bucket := range result.Aggregations["timeline"].Buckets {
		total += bucket.Count
	}
	if total != 2 {
		t.Errorf("date histogram count = %d, want 2", total)
	}
	bucketTypes := map[string]int{}
	for _, bucket := range result.Aggregations["errors"].Buckets {
		key, ok := bucket.Key.(string)
		if !ok || bucket.Count != 1 {
			t.Fatalf("unexpected terms bucket: %+v", bucket)
		}
		bucketTypes[key] += bucket.Count
	}
	if len(bucketTypes) != 2 || bucketTypes["TimeoutException"] != 1 || bucketTypes["SQLException"] != 1 {
		t.Errorf("unexpected terms buckets: %v", bucketTypes)
	}
}

func checkKibanaObjects(t *testing.T, client *http.Client, kibana, runID string) {
	t.Helper()
	viewPath := kibana + "/api/data_views/data_view"
	stackJSON(t, client, http.MethodPost, viewPath,
		fmt.Sprintf(`{"override":true,"data_view":{"id":%q,"name":%q,"title":"logs","timeFieldName":"@timestamp"}}`, runID, runID), nil)
	var view struct {
		DataView struct{ ID, Title, TimeFieldName string } `json:"data_view"`
	}
	stackJSON(t, client, http.MethodGet, viewPath+"/"+runID, "", &view)
	if view.DataView.ID != runID || view.DataView.Title != "logs" || view.DataView.TimeFieldName != "@timestamp" {
		t.Fatalf("unexpected data view: %+v", view.DataView)
	}

	dashboardPath := kibana + "/api/dashboards/dashboard/" + runID
	stackJSON(t, client, http.MethodPost, dashboardPath, fmt.Sprintf(`{"attributes":{"title":%q}}`, runID), nil)
	var dashboard struct {
		Item struct {
			ID, Type   string
			Attributes struct{ Title string }
		}
	}
	stackJSON(t, client, http.MethodGet, dashboardPath, "", &dashboard)
	if dashboard.Item.ID != runID || dashboard.Item.Type != "dashboard" || dashboard.Item.Attributes.Title != runID {
		t.Fatalf("unexpected dashboard: %+v", dashboard.Item)
	}
}

func waitForKibana(t *testing.T, client *http.Client, baseURL string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/api/status")
		if err == nil {
			var status struct {
				Version struct{ Number string }
				Status  struct{ Overall struct{ Level string } }
			}
			err = json.NewDecoder(resp.Body).Decode(&status)
			_ = resp.Body.Close()
			if err == nil && status.Status.Overall.Level == "available" {
				if status.Version.Number != testedKibanaVersion {
					t.Fatalf("Kibana reports %q, want %s", status.Version.Number, testedKibanaVersion)
				}
				return
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("Kibana at %s did not become available", baseURL)
}

func stackJSON(t *testing.T, client *http.Client, method, url, body string, dst any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.HasSuffix(url, "/_msearch") {
		req.Header.Set("Content-Type", "application/x-ndjson")
	}
	req.Header.Set("kbn-xsrf", "kibana-stack-test")
	if strings.Contains(url, "/api/dashboards/") {
		req.Header.Set("x-elastic-internal-origin", "kibana")
		req.Header.Set("elastic-api-version", "1")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		t.Fatalf("%s %s: HTTP %d: %s", method, url, resp.StatusCode, msg)
	}
	if dst != nil {
		if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
			t.Fatalf("%s %s: decode response: %v", method, url, err)
		}
	}
}
