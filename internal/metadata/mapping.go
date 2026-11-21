package metadata

import "net/http"

func (r *Registry) mapping(w http.ResponseWriter, req *http.Request) error {
	selector := metadataIndexSelector(req.URL.Path, "/_mapping")
	mappings := r.declaredMappings(selector)
	result := make(map[string]any, len(mappings))
	for index, mapping := range mappings {
		result[index] = map[string]any{"mappings": mapping}
	}
	if streams := r.unmappedStreams(selector, mappings); len(streams) > 0 {
		properties := r.cachedProperties()
		for _, stream := range streams {
			result[stream] = map[string]any{"mappings": map[string]any{"properties": properties}}
		}
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

// cachedProperties returns ES-typed field properties from the VL field cache,
// or an empty map if the cache is absent, errored, or empty.
func (r *Registry) cachedProperties() map[string]any {
	if r.cache == nil {
		return map[string]any{}
	}
	fields, err := r.cache.Get()
	if err != nil || len(fields) == 0 {
		return map[string]any{}
	}
	props := make(map[string]any, len(fields))
	for _, f := range fields {
		props[f.Name] = map[string]any{"type": vlTypeToES(f.Type)}
	}
	return props
}

func vlTypeToES(vlType string) string {
	switch vlType {
	case "long", "integer", "int":
		return "long"
	case "float", "double":
		return "double"
	case "bool", "boolean":
		return "boolean"
	case "date", "datetime", "time":
		return "date"
	case "keyword":
		return "keyword"
	default:
		return "text"
	}
}
