//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/metadata"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/proxy"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/query"
)

// newSmokeServer boots the full proxy handler with only the dependencies the
// metadata/security/default routes need (no VictoriaLogs or BoltDB).
func newSmokeServer(t *testing.T) *httptest.Server {
	t.Helper()
	p := proxy.New(proxy.Options{
		Translator: query.New(),
		Metadata:   metadata.NewRegistry(metadata.RegistryConfig{}),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Security:   metadata.SecurityHandler,
	})
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return srv
}

func TestSmoke_ClusterHealthStub(t *testing.T) {
	srv := newSmokeServer(t)

	resp, err := http.Get(srv.URL + "/_cluster/health")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: want 200 got %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "green" {
		t.Errorf("cluster status: want green got %v", body["status"])
	}
}

func TestSmoke_SecurityStub(t *testing.T) {
	srv := newSmokeServer(t)

	resp, err := http.Get(srv.URL + "/_security/_authenticate")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("security authenticate: want 200 got %d", resp.StatusCode)
	}
}

func TestSmoke_UnknownPathReturns404(t *testing.T) {
	srv := newSmokeServer(t)

	resp, err := http.Get(srv.URL + "/definitely/not/a/route")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown path: want 404 got %d", resp.StatusCode)
	}
}

// TestSmoke_ESQLRejectedGracefully exercises the full proxy path (classify →
// log-query route) for ES|QL: POST /_query must surface a typed
// unsupported_feature 400 (not a 404), so Kibana's Discover ES|QL mode fails cleanly.
func TestSmoke_ESQLRejectedGracefully(t *testing.T) {
	srv := newSmokeServer(t)

	resp, err := http.Post(srv.URL+"/_query", "application/json",
		strings.NewReader(`{"query":"FROM logs | EVAL x = latency_ms * 2"}`))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ES|QL /_query: want 400 got %d", resp.StatusCode)
	}
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Type != "unsupported_feature" {
		t.Errorf("ES|QL error.type: want unsupported_feature got %q", body.Error.Type)
	}
}

// TestSmoke_IndexCreateAcknowledged verifies bare PUT /{index} is acknowledged
// end to end — clears Kibana's plugin-index boot warnings (.apm-agent-configuration,
// .asset-criticality-*).
func TestSmoke_IndexCreateAcknowledged(t *testing.T) {
	srv := newSmokeServer(t)

	req, err := http.NewRequest(http.MethodPut, srv.URL+"/.apm-agent-configuration", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT index: want 200 got %d", resp.StatusCode)
	}
	var body struct {
		Acknowledged       bool   `json:"acknowledged"`
		ShardsAcknowledged bool   `json:"shards_acknowledged"`
		Index              string `json:"index"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Acknowledged || !body.ShardsAcknowledged || body.Index != ".apm-agent-configuration" {
		t.Errorf("index create body: %+v, want acknowledged+shards_acknowledged+index", body)
	}
}

// TestSmoke_IndexWriteOpsAcknowledged verifies _update_by_query and
// _delete_by_query on non-saved-object indices are acked as no-ops end to end —
// keeps plugin migration tasks (e.g. asset-criticality) from erroring.
func TestSmoke_IndexWriteOpsAcknowledged(t *testing.T) {
	srv := newSmokeServer(t)

	for _, c := range []struct{ path, key string }{
		{"/.asset-criticality.x/_update_by_query", "updated"},
		{"/my-index/_delete_by_query", "deleted"},
	} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+c.path,
			strings.NewReader(`{"query":{"match_all":{}}}`))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: want 200 got %d", c.path, resp.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if v, _ := body[c.key].(float64); v != 0 {
			t.Errorf("%s: %s = %v, want 0 (no-op)", c.path, c.key, body[c.key])
		}
	}
}

// TestSmoke_IndexSettingsAcknowledged verifies PUT /{index}/_settings is acked
// end to end — the eventLog plugin marks its indices hidden via this op.
func TestSmoke_IndexSettingsAcknowledged(t *testing.T) {
	srv := newSmokeServer(t)

	req, err := http.NewRequest(http.MethodPut, srv.URL+"/error/_settings",
		strings.NewReader(`{"index":{"hidden":true}}`))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT _settings: want 200 got %d", resp.StatusCode)
	}
	var body struct {
		Acknowledged bool `json:"acknowledged"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Acknowledged {
		t.Error("PUT _settings: want acknowledged")
	}
}
