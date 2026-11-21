package metadata

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestFieldCapsDeclaredTypesAndSelectors(t *testing.T) {
	registry := NewRegistry(RegistryConfig{
		IndexMappings: func() map[string]json.RawMessage {
			return map[string]json.RawMessage{
				"sample-a": json.RawMessage(`{"properties":{"text":{"type":"text"},"number":{"type":"double"},"keyword":{"type":"keyword"}}}`),
				"sample-b": json.RawMessage(`{"properties":{"text":{"type":"text"},"number":{"type":"long"},"keyword":{"type":"keyword"}}}`),
				"outside":  json.RawMessage(`{"properties":{"number":{"type":"boolean"}}}`),
			}
		},
	})
	read := func(method, url, body string) map[string]map[string]fieldCapability {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		rec := httptest.NewRecorder()
		if err := registry.Handler(req.URL.Path)(rec, req); err != nil {
			t.Fatal(err)
		}
		var response struct {
			Indices []string
			Fields  map[string]map[string]fieldCapability
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(response.Indices, []string{"sample-a", "sample-b"}) {
			t.Fatalf("matched indices = %v", response.Indices)
		}
		return response.Fields
	}

	fields := read(http.MethodGet, "/sample-*/_field_caps?fields=numb*,text", "")
	wantNumber := map[string]fieldCapability{
		"double": {Type: "double", Searchable: true, Aggregatable: true, Indices: []string{"sample-a"}},
		"long":   {Type: "long", Searchable: true, Aggregatable: true, Indices: []string{"sample-b"}},
	}
	if !reflect.DeepEqual(fields["number"], wantNumber) {
		t.Fatalf("number capabilities = %#v", fields["number"])
	}
	wantText := map[string]fieldCapability{"text": {Type: "text", Searchable: true}}
	if len(fields) != 2 || !reflect.DeepEqual(fields["text"], wantText) {
		t.Fatalf("selected capabilities = %#v", fields)
	}

	fields = read(http.MethodPost, "/sample-a,sample-b/_field_caps", `{"fields":["text"]}`)
	if len(fields) != 1 || !reflect.DeepEqual(fields["text"], wantText) {
		t.Fatalf("body field selection = %#v", fields)
	}
}
