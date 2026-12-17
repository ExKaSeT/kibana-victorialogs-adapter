package metadata

import (
	"context"
	"net/http"

	"example.com/kibana-victorialogs-adapter/internal/logfields"
)

func (r *Registry) mapping(w http.ResponseWriter, req *http.Request) error {
	selector := metadataIndexSelector(req.URL.Path, "/_mapping")
	mappings := r.declaredMappings(selector)
	result := make(map[string]any, len(mappings))
	for index, mapping := range mappings {
		result[index] = map[string]any{"mappings": mapping}
	}
	if streams := r.unmappedStreams(selector, mappings); len(streams) > 0 {
		properties, err := r.inferredProperties(req.Context())
		if err != nil {
			return err
		}
		for _, stream := range streams {
			result[stream] = map[string]any{"mappings": map[string]any{"properties": properties}}
		}
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

func (r *Registry) inferredProperties(ctx context.Context) (map[string]MappingField, error) {
	properties := map[string]MappingField{esTimeField: {Type: "date"}}
	if r.cache == nil {
		return properties, nil
	}
	fields, err := r.cache.Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		if internalVLFields[f.Name] || f.Name == esTimeField {
			continue
		}
		typ := vlTypeToES(f.Type)
		if f.Name == logfields.Message {
			typ = "text"
		}
		field := MappingField{Type: typ}
		if r.streamFields[f.Name] {
			field.Type = "keyword"
			field.StreamField = f.Name
		}
		properties[f.Name] = field
	}
	for name, field := range properties {
		if _, exists := properties[name+".keyword"]; !exists && (field.Type == "text" || field.StreamField != "") {
			field.Fields = map[string]MappingField{"keyword": {Type: "keyword", StreamField: field.StreamField}}
			properties[name] = field
		}
	}
	return properties, nil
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
