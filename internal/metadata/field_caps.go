package metadata

import "net/http"

const (
	esTimeField = "@timestamp"
	vlTimeField = "_time"
)

// internalVLFields are VictoriaLogs bookkeeping fields not surfaced to Kibana.
// _time is excluded here because it is advertised as @timestamp instead.
var internalVLFields = map[string]bool{"_stream": true, "_stream_id": true, vlTimeField: true}

func (r *Registry) fieldCaps(w http.ResponseWriter, _ *http.Request) error {
	// The response formatter maps VL _time -> @timestamp, so always advertise the
	// time field as a date; a Kibana data view needs it for time-based Discover.
	fieldsMap := map[string]any{
		esTimeField: fieldCapEntry("date", r.streams),
	}

	if r.cache != nil {
		if fields, err := r.cache.Get(); err == nil {
			for _, f := range fields {
				if internalVLFields[f.Name] {
					continue
				}
				// VictoriaLogs does not report types; treat log fields as keyword
				// so Discover can filter and aggregate on them.
				esType := vlTypeToES(f.Type)
				if esType == "text" {
					esType = "keyword"
				}
				fieldsMap[f.Name] = fieldCapEntry(esType, r.streams)
			}
		}
	}

	// ES _field_caps includes the matched indices at the top level; Kibana's data
	// view creation reads indices[0], so this must be present and non-empty.
	writeJSON(w, http.StatusOK, map[string]any{
		"indices": r.streams,
		"fields":  fieldsMap,
	})
	return nil
}

func fieldCapEntry(esType string, streams []string) map[string]any {
	return map[string]any{
		esType: map[string]any{
			"type":                     esType,
			"searchable":               true,
			"aggregatable":             esType != "text",
			"indices":                  streams,
			"non_searchable_indices":   []any{},
			"non_aggregatable_indices": []any{},
		},
	}
}
