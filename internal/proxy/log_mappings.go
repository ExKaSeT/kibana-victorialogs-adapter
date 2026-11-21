package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/savedobjects"
)

func (p *Proxy) createLogIndex(w http.ResponseWriter, r *http.Request) {
	index := strings.TrimPrefix(r.URL.Path, "/")
	var request struct {
		Mappings json.RawMessage `json:"mappings"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil && err != io.EOF {
			writeJSONError(w, http.StatusBadRequest, "invalid index definition")
			return
		}
	}
	if p.savedobjects != nil {
		meta := savedobjects.IndexMeta{Mappings: request.Mappings, Declared: true}
		if err := p.savedobjects.Store.SetIndexMeta(index, meta); err != nil {
			p.logger.Error("save log index declaration", "error", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to save index declaration")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged": true, "shards_acknowledged": true, "index": index,
	})
}

func (p *Proxy) logFieldTypes(index string) map[string]string {
	if p.savedobjects == nil {
		return nil
	}
	store := p.savedobjects.Store
	mappings := map[string]json.RawMessage{index: store.IndexMeta(index).Mappings}
	if index == "" || strings.ContainsAny(index, "*,?") || index == "_all" {
		mappings = metadata.MatchMappings(store.IndexMappings(), index)
	}
	types := make(map[string]string)
	for _, raw := range mappings {
		for name, definition := range metadata.ParseMappingFields(raw) {
			current, present := types[name]
			switch {
			case !present:
				types[name] = definition.Type
			case current == definition.Type:
			case current == "date" && definition.Type == "date_nanos",
				current == "date_nanos" && definition.Type == "date":
				types[name] = "date_nanos"
			default:
				types[name] = ""
			}
		}
	}
	return types
}

func applyLogSortMapping(types map[string]string, page *logPage) {
	for i := range page.sort {
		field := &page.sort[i]
		field.mappingType = types[field.field]
		if field.field == "@timestamp" && field.mappingType == "" {
			field.mappingType = "date"
		}
	}
	page.collapseType = types[page.collapse]
}
