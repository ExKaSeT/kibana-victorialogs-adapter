package savedobjects

import (
	"encoding/json"
	"io"
	"net/http"
)

var defaultMappings = json.RawMessage(`{"dynamic":"false","properties":{}}`)
var defaultSettings = json.RawMessage(`{"index":{"number_of_shards":"1","number_of_replicas":"0"}}`)

// IndexAdmin handles bare-index requests: GET (get index), HEAD (exists),
// PUT (create with optional mappings/aliases body) and DELETE.
func (h *Handler) IndexAdmin(w http.ResponseWriter, r *http.Request, idx string) {
	switch r.Method {
	case http.MethodGet:
		h.getIndices(w, idx)
	case http.MethodHead:
		if h.Store.IndexExists(h.Store.ResolveIndex(idx)) {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	case http.MethodPut:
		h.createIndex(w, r, idx)
	case http.MethodDelete:
		_ = h.Store.DeleteIndex(idx)
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", r.Method)
	}
}

// getIndices serves GET /<index|alias>[,<index|alias>...]. Returns the ES
// get-index shape per matching concrete index, or {} when none exist (which is
// how saved-object migration detects a fresh install).
func (h *Handler) getIndices(w http.ResponseWriter, list string) {
	out := map[string]any{}
	for _, idx := range h.Store.MatchIndices(list) {
		out[idx] = h.indexInfo(idx)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) indexInfo(index string) map[string]any {
	meta := h.Store.IndexMeta(index)
	mappings := meta.Mappings
	if len(mappings) == 0 {
		mappings = defaultMappings
	}
	settings := meta.Settings
	if len(settings) == 0 {
		settings = defaultSettings
	}
	aliases := map[string]any{}
	for _, a := range h.Store.AliasesOf(index) {
		aliases[a] = map[string]any{}
	}
	return map[string]any{
		"aliases":  aliases,
		"mappings": mappings,
		"settings": settings,
	}
}

// createIndex handles PUT /<index>, honoring an optional ES create-index body
// of {settings, mappings, aliases} so migration's CREATE_NEW_TARGET works.
func (h *Handler) createIndex(w http.ResponseWriter, r *http.Request, idx string) {
	body, _ := io.ReadAll(r.Body)
	var spec struct {
		Settings json.RawMessage            `json:"settings"`
		Mappings json.RawMessage            `json:"mappings"`
		Aliases  map[string]json.RawMessage `json:"aliases"`
	}
	if len(body) > 0 {
		_ = json.Unmarshal(body, &spec)
	}
	if err := h.Store.CreateIndex(idx); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	if len(spec.Mappings) > 0 || len(spec.Settings) > 0 {
		_ = h.Store.SetIndexMeta(idx, IndexMeta{Mappings: spec.Mappings, Settings: spec.Settings})
	}
	for alias := range spec.Aliases {
		_ = h.Store.SetAlias(alias, idx)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged":        true,
		"shards_acknowledged": true,
		"index":               idx,
	})
}

// Mapping handles GET/PUT /<index>/_mapping. PUT persists the mapping (migration's
// UPDATE_TARGET_MAPPINGS); GET echoes what was stored, or a permissive default.
func (h *Handler) Mapping(w http.ResponseWriter, r *http.Request, idx string) {
	idx = h.Store.ResolveIndex(idx)
	if r.Method == http.MethodPut {
		body, _ := io.ReadAll(r.Body)
		if len(body) > 0 {
			// Kibana migration PUTs mappings in two steps (properties, then _meta);
			// merge so neither overwrites the other, keeping a complete mapping.
			merged := mergeMappingJSON(h.Store.IndexMeta(idx).Mappings, body)
			_ = h.Store.SetIndexMeta(idx, IndexMeta{Mappings: merged})
		}
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
		return
	}
	mappings := h.Store.IndexMeta(idx).Mappings
	if len(mappings) == 0 {
		mappings = defaultMappings
	}
	writeJSON(w, http.StatusOK, map[string]any{
		idx: map[string]any{"mappings": mappings},
	})
}

func (h *Handler) Settings(w http.ResponseWriter, _ *http.Request, idx string) {
	idx = h.Store.ResolveIndex(idx)
	if !h.requireIndex(w, idx) {
		return
	}
	settings := h.Store.IndexMeta(idx).Settings
	if len(settings) == 0 {
		settings = defaultSettings
	}
	writeJSON(w, http.StatusOK, map[string]any{
		idx: map[string]any{"settings": settings},
	})
}

// mergeMappingJSON deep-merges an incoming mapping body into the existing one so
// successive PUT _mapping calls (properties, then _meta) accumulate.
func mergeMappingJSON(existing, incoming json.RawMessage) json.RawMessage {
	var overlay map[string]any
	if json.Unmarshal(incoming, &overlay) != nil {
		return incoming
	}
	base := map[string]any{}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &base)
	}
	deepMerge(base, overlay)
	out, err := json.Marshal(base)
	if err != nil {
		return incoming
	}
	return out
}

// requireIndex writes a 404 index_not_found_exception and returns false when
// the named index is missing. Returns true when the request may proceed.
func (h *Handler) requireIndex(w http.ResponseWriter, idx string) bool {
	if h.Store.IndexExists(idx) {
		return true
	}
	writeErr(w, http.StatusNotFound, "index_not_found_exception", idx)
	return false
}
