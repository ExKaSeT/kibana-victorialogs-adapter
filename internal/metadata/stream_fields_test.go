package metadata

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/cache"
)

func TestStreamFieldMappingAndCapabilities(t *testing.T) {
	registry := streamFieldRegistry(
		cache.FieldMeta{Name: "app", Type: "text"},
		cache.FieldMeta{Name: "container.name", Type: "text"},
		cache.FieldMeta{Name: "agent", Type: "text"},
	)
	var mappings map[string]struct {
		Mappings MappingField
	}
	readStreamFieldMetadata(t, registry, "/logs/_mapping", &mappings)
	properties := mappings["logs"].Mappings.Properties
	for _, name := range []string{"app", "container.name", "agent"} {
		want := "keyword"
		if name == "agent" {
			want = "text"
		}
		field := properties[name]
		alias := field.Fields["keyword"]
		if field.Type != want || alias.Type != "keyword" {
			t.Errorf("%s mapping = %#v", name, field)
		}
	}
	if _, found := properties["missing"]; found {
		t.Error("configuration advertised an undiscovered field")
	}

	var capabilities struct {
		Fields map[string]map[string]fieldCapability
	}
	readStreamFieldMetadata(t, registry, "/logs/_field_caps", &capabilities)
	for _, name := range []string{"app", "app.keyword", "container.name", "container.name.keyword", "agent.keyword"} {
		capability := capabilities.Fields[name]["keyword"]
		if !capability.Searchable || !capability.Aggregatable {
			t.Errorf("%s keyword capability = %#v", name, capability)
		}
	}
	if capability := capabilities.Fields["agent"]["text"]; !capability.Searchable || capability.Aggregatable {
		t.Errorf("agent text capability = %#v", capability)
	}

	definitions, err := registry.LogFields(t.Context(), "logs", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app": "app", "app.keyword": "app", "container.name": "container.name", "container.name.keyword": "container.name"}
	if labels := StreamLabels(definitions); !maps.Equal(labels, want) {
		t.Errorf("stream labels = %v, want %v", labels, want)
	}
	if source := definitions["logs"]["app.keyword"].SourceField; source != "app" {
		t.Errorf("app.keyword source = %q", source)
	}
}

func TestStreamFieldDeclaredAndPhysicalDefinitions(t *testing.T) {
	registry := streamFieldRegistry(
		cache.FieldMeta{Name: "app", Type: "text"},
		cache.FieldMeta{Name: "app.keyword", Type: "long"},
	)
	mappings := map[string]json.RawMessage{
		"logs-declared": json.RawMessage(`{"properties":{"app":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":12}}}}}`),
	}
	registry.indexMappings = func() map[string]json.RawMessage { return mappings }

	var capabilities struct {
		Fields map[string]map[string]fieldCapability
	}
	readStreamFieldMetadata(t, registry, "/logs*/_field_caps", &capabilities)
	if !capabilities.Fields["app"]["text"].Searchable || !capabilities.Fields["app"]["keyword"].Aggregatable {
		t.Errorf("mixed primary definitions = %#v", capabilities.Fields["app"])
	}
	if !capabilities.Fields["app.keyword"]["long"].Aggregatable || !capabilities.Fields["app.keyword"]["keyword"].Aggregatable {
		t.Errorf("mixed subfield definitions = %#v", capabilities.Fields["app.keyword"])
	}

	inferred, err := registry.LogFields(t.Context(), "logs", nil)
	if err != nil {
		t.Fatal(err)
	}
	physical := inferred["logs"]["app.keyword"]
	if physical.Type != "long" || physical.SourceField != "" || physical.StreamField != "" {
		t.Errorf("physical field definition = %#v", physical)
	}
	if labels := StreamLabels(inferred); !maps.Equal(labels, map[string]string{"app": "app"}) {
		t.Errorf("physical field resolved as a label: %v", labels)
	}

	mixed, err := registry.LogFields(t.Context(), "logs*", mappings)
	if err != nil {
		t.Fatal(err)
	}
	explicit := mixed["logs-declared"]["app.keyword"]
	if explicit.Type != "keyword" || explicit.SourceField != "app" {
		t.Errorf("declared field definition = %#v", explicit)
	}
	if labels := StreamLabels(mixed); len(labels) != 0 {
		t.Errorf("mixed schema resolved as stream labels: %v", labels)
	}
}

func TestStreamLabelsRequireAutomaticDefinitionsOnEveryIndex(t *testing.T) {
	registry := streamFieldRegistry(cache.FieldMeta{Name: "app", Type: "text"})
	for _, mapping := range []json.RawMessage{
		json.RawMessage(`{}`),
		json.RawMessage(`{"properties":{"app":{"type":"keyword","fields":{"keyword":{"type":"keyword"}}}}}`),
	} {
		fields, err := registry.LogFields(t.Context(), "logs*", map[string]json.RawMessage{"logs-declared": mapping})
		if err != nil {
			t.Fatal(err)
		}
		if len(fields) != 2 || fields["logs"]["app.keyword"].SourceField != "app" {
			t.Fatalf("mixed fields did not include both indices: %v", fields)
		}
		if labels := StreamLabels(fields); len(labels) != 0 {
			t.Errorf("mapping %s allowed stream selectors: %v", mapping, labels)
		}
	}
}

func streamFieldRegistry(fields ...cache.FieldMeta) *Registry {
	fc := cache.NewFieldCache(cache.Config{})
	fc.SetFetchFunc(func(string) ([]cache.FieldMeta, error) { return fields, nil })
	return NewRegistry(RegistryConfig{Cache: fc, StreamFields: []string{"app", "container.name", "missing"}})
}

func readStreamFieldMetadata(t *testing.T, registry *Registry, uri string, result any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, uri, nil)
	rec := httptest.NewRecorder()
	if err := registry.Handler(req.URL.Path)(rec, req); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("%s returned %d: %s", uri, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
		t.Fatal(err)
	}
}

func TestPhysicalMappingFieldShadowsVirtualAlias(t *testing.T) {
	mapping := json.RawMessage(`{"properties":{
		"env":{"type":"text","fields":{"keyword":{"type":"keyword"}}},
		"env.keyword":{"type":"keyword"}
	}}`)
	got := ParseMappingFields(mapping)["env.keyword"]
	if got.Type != "keyword" || got.SourceField != "" {
		t.Fatalf("physical field = %#v", got)
	}
}
