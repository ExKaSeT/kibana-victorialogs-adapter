package metadata

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestResolveIndexIncludesMatchingStreamsAndDeclaredMappings(t *testing.T) {
	r := NewRegistry(RegistryConfig{
		Streams: []string{"logs", "logs-mapped"},
		IndexMappings: func() map[string]json.RawMessage {
			return map[string]json.RawMessage{
				".kibana": json.RawMessage("{}"), "logs-mapped": json.RawMessage("{}"),
				"flights": json.RawMessage("{}"),
			}
		},
	})
	for selector, want := range map[string][]string{
		"*": {"flights", "logs", "logs-mapped"}, "logs*": {"logs", "logs-mapped"},
		"flights": {"flights"}, "missing": {},
	} {
		request := httptest.NewRequest(http.MethodGet, "/_resolve/index/"+selector, nil)
		rec := httptest.NewRecorder()
		if err := r.resolveIndex(rec, request); err != nil {
			t.Fatal(err)
		}
		var got struct{ Indices []struct{ Name string } }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, index := range got.Indices {
			names = append(names, index.Name)
		}
		if rec.Code != http.StatusOK || !slices.Equal(names, want) {
			t.Errorf("%s: got status %d and %v, want %v", selector, rec.Code, names, want)
		}
	}
}
