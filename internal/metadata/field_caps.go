package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	esTimeField = "@timestamp"
	vlTimeField = "_time"
)

// _time is advertised as @timestamp. The other fields are adapter metadata.
var internalVLFields = map[string]bool{"_id": true, "_stream": true, "_stream_id": true, vlTimeField: true}

type fieldCapability struct {
	Type                 string   `json:"type"`
	Searchable           bool     `json:"searchable"`
	Aggregatable         bool     `json:"aggregatable"`
	Indices              []string `json:"indices,omitempty"`
	NonSearchableIndices []string `json:"non_searchable_indices,omitempty"`
	NonAggregateIndices  []string `json:"non_aggregatable_indices,omitempty"`
}

func (r *Registry) fieldCaps(w http.ResponseWriter, req *http.Request) error {
	fields, err := requestedFields(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid field capabilities body", "status": http.StatusBadRequest})
		return nil
	}
	selector := metadataIndexSelector(req.URL.Path, "/_field_caps")
	mappings := r.declaredMappings(selector)
	fieldsByIndex, err := r.LogFields(req.Context(), selector, mappings)
	if err != nil {
		return err
	}
	indices := make([]string, 0, len(fieldsByIndex))
	caps := make(map[string]map[string]fieldCapability)
	for index, definitions := range fieldsByIndex {
		indices = append(indices, index)
		addFieldCaps(caps, index, definitions, fields)
	}
	finishFieldCaps(caps)
	slices.Sort(indices)
	writeJSON(w, http.StatusOK, map[string]any{"indices": indices, "fields": caps})
	return nil
}

func requestedFields(req *http.Request) (string, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return req.URL.Query().Get("fields"), nil
	}
	var body struct {
		Fields []string `json:"fields"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if fields := req.URL.Query().Get("fields"); fields != "" {
		return fields, nil
	}
	return strings.Join(body.Fields, ","), nil
}

func (r *Registry) unmappedStreams(selector string, mappings map[string]json.RawMessage) []string {
	var indices []string
	for _, stream := range r.streams {
		if _, declared := mappings[stream]; !declared && (len(mappings) == 0 || matchesPattern(stream, selector)) {
			indices = append(indices, stream)
		}
	}
	return indices
}

// LogFields resolves the field definitions used by both discovery and search.
func (r *Registry) LogFields(ctx context.Context, selector string, mappings map[string]json.RawMessage) (map[string]map[string]MappingField, error) {
	result := make(map[string]map[string]MappingField, len(mappings))
	for index, raw := range mappings {
		result[index] = ParseMappingFields(raw)
	}
	if r != nil {
		if streams := r.unmappedStreams(selector, mappings); len(streams) > 0 {
			fields := make(map[string]MappingField)
			properties, err := r.inferredProperties(ctx)
			if err != nil {
				return nil, err
			}
			flattenMappingFields(fields, "", "", properties)
			for _, index := range streams {
				result[index] = fields
			}
		}
	}
	return result, nil
}

func addFieldCaps(caps map[string]map[string]fieldCapability, index string, fields map[string]MappingField, selector string) {
	for name, field := range fields {
		if internalVLFields[name] || !matchesPattern(name, selector) {
			continue
		}
		typ := field.Type
		if typ == "constant_keyword" || typ == "wildcard" {
			typ = "keyword"
		}
		if caps[name] == nil {
			caps[name] = make(map[string]fieldCapability)
		}
		capability := caps[name][typ]
		capability.Type = typ
		capability.Indices = append(capability.Indices, index)
		searchable, aggregatable := field.capabilities()
		if !searchable {
			capability.NonSearchableIndices = append(capability.NonSearchableIndices, index)
		}
		if !aggregatable {
			capability.NonAggregateIndices = append(capability.NonAggregateIndices, index)
		}
		caps[name][typ] = capability
	}
}

func (field MappingField) capabilities() (searchable, aggregatable bool) {
	indexed := field.Index == nil || *field.Index
	docValues := field.DocValues == nil || *field.DocValues
	switch field.Type {
	case "object", "nested", "binary":
		return false, false
	case "text":
		return indexed, field.Fielddata
	case "geo_point":
		return indexed, docValues
	default:
		return indexed || docValues, docValues
	}
}

func finishFieldCaps(caps map[string]map[string]fieldCapability) {
	for _, byType := range caps {
		for typ, capability := range byType {
			count := len(capability.Indices)
			capability.Searchable = len(capability.NonSearchableIndices) == 0
			capability.Aggregatable = len(capability.NonAggregateIndices) == 0
			if len(byType) == 1 {
				capability.Indices = nil
			}
			if len(capability.NonSearchableIndices) == count {
				capability.NonSearchableIndices = nil
			}
			if len(capability.NonAggregateIndices) == count {
				capability.NonAggregateIndices = nil
			}
			slices.Sort(capability.Indices)
			slices.Sort(capability.NonSearchableIndices)
			slices.Sort(capability.NonAggregateIndices)
			byType[typ] = capability
		}
	}
}
