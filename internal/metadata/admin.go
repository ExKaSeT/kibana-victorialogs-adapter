package metadata

import "net/http"

// This file stubs the cluster/index administration endpoints Kibana's Stack
// Management and Data Views (index pattern) flows call. They return empty-but-
// valid shapes so the UI loads instead of erroring on a 404.

// resolveIndex serves GET /_resolve/index/<pattern>, reporting the configured
// VictoriaLogs streams as resolvable indices so a data view can be created.
func (r *Registry) resolveIndex(w http.ResponseWriter, _ *http.Request) error {
	indices := make([]map[string]any, 0, len(r.streams))
	for _, s := range r.streams {
		indices = append(indices, map[string]any{"name": s, "attributes": []string{"open"}})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"indices": indices, "aliases": []any{}, "data_streams": []any{},
	})
	return nil
}

// resolveCluster serves GET /_resolve/cluster/<pattern>.
func (r *Registry) resolveCluster(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"(local)": map[string]any{"connected": true, "skip_unavailable": false},
	})
	return nil
}

// indexStats serves GET /_stats and GET /<index>/_stats.
func (r *Registry) indexStats(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"_shards": map[string]any{"total": 1, "successful": 1, "failed": 0},
		"_all":    map[string]any{"primaries": map[string]any{}, "total": map[string]any{}},
		"indices": map[string]any{},
	})
	return nil
}

// stubJSON returns a handler that always writes the given static body.
func stubJSON(body map[string]any) StubHandler {
	return func(w http.ResponseWriter, _ *http.Request) error {
		writeJSON(w, http.StatusOK, body)
		return nil
	}
}

func (r *Registry) registerAdmin() {
	r.handlers["/_resolve/index"] = r.resolveIndex
	r.handlers["/_resolve/cluster"] = r.resolveCluster
	r.handlers["/_stats"] = r.indexStats
	r.handlers["/_index_template"] = stubJSON(map[string]any{"index_templates": []any{}})
	r.handlers["/_component_template"] = stubJSON(map[string]any{"component_templates": []any{}})
	r.handlers["/_data_stream"] = stubJSON(map[string]any{"data_streams": []any{}})
	r.handlers["/_ilm/policy"] = stubJSON(map[string]any{})
	r.handlers["/_slm/policy"] = stubJSON(map[string]any{})
	r.handlers["/_snapshot"] = stubJSON(map[string]any{})
	r.handlers["/_rollup/job"] = stubJSON(map[string]any{"jobs": []any{}})
	r.handlers["/_enrich/policy"] = stubJSON(map[string]any{"policies": []any{}})
	r.handlers["/_remote/info"] = stubJSON(map[string]any{})
	r.handlers["/_template"] = stubJSON(map[string]any{})
}
