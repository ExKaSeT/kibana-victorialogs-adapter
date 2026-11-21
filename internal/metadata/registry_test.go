package metadata

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/cache"
)

func TestRegistry_DefaultEndpoints(t *testing.T) {
	r := NewRegistry(RegistryConfig{})
	endpoints := []string{
		"/", "/_cluster/health", "/_cluster/settings", "/_nodes", "/_mapping",
		"/_field_caps", "/_aliases", "/_cat/indices",
	}
	for _, path := range endpoints {
		if r.Handler(path) == nil {
			t.Errorf("Handler(%q) = nil, want handler", path)
		}
	}
	if r.Handler("/unknown") != nil {
		t.Error("Handler('/unknown') should be nil")
	}
}

func TestRegistry_RootInfo(t *testing.T) {
	r := NewRegistry(RegistryConfig{Version: "8.17.0"})
	h := r.Handler("/")
	if h == nil {
		t.Fatal("Handler(\"/\") = nil, want root info handler")
	}
	rec := httptest.NewRecorder()
	if err := h(rec, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"tagline"`, "You Know, for Search", `"number":"8.17.0"`, `"build_flavor":"default"`, `"cluster_name"`} {
		if !strings.Contains(body, want) {
			t.Errorf("root info body missing %q: %s", want, body)
		}
	}
}

func TestRegistry_DefaultVersion(t *testing.T) {
	r := NewRegistry(RegistryConfig{})
	for _, path := range []string{"/", "/_nodes"} {
		rec := httptest.NewRecorder()
		if err := r.Handler(path)(rec, httptest.NewRequest(http.MethodGet, path, nil)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(rec.Body.String(), `"8.19.25"`) {
			t.Errorf("%s: want version 8.19.25, got %s", path, rec.Body.String())
		}
	}
}

func TestRegistry_FieldCaps_NilCache(t *testing.T) {
	r := NewRegistry(RegistryConfig{})
	rec := httptest.NewRecorder()
	h := r.Handler("/_field_caps")
	if err := h(rec, httptest.NewRequest(http.MethodGet, "/_field_caps", nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"fields"`) {
		t.Errorf("body missing 'fields' key: %s", rec.Body.String())
	}
}

func TestRegistry_FieldCaps_WithCache(t *testing.T) {
	fc := cache.NewFieldCache(cache.Config{TTL: 60e9})
	fc.SetFetchFunc(func(string) ([]cache.FieldMeta, error) {
		return []cache.FieldMeta{{Name: "message", Type: "text"}}, nil
	})

	r := NewRegistry(RegistryConfig{Cache: fc})
	rec := httptest.NewRecorder()
	h := r.Handler("/_field_caps")
	if err := h(rec, httptest.NewRequest(http.MethodGet, "/_field_caps", nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "message") {
		t.Errorf("expected 'message' field in response, got: %s", rec.Body.String())
	}
}
