package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/savedobjects"
)

const defaultFieldSetting = "index.query.default_field"

func (p *Proxy) updateLogIndexSettings(w http.ResponseWriter, r *http.Request) {
	var settings map[string]json.RawMessage
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&settings); err != nil && err != io.EOF {
			writeJSONError(w, http.StatusBadRequest, "invalid index settings")
			return
		}
	}
	if value, ok := settings[defaultFieldSetting]; ok {
		var fields []string
		var single string
		switch {
		case json.Unmarshal(value, &fields) == nil:
		case json.Unmarshal(value, &single) == nil:
			fields = []string{single}
		default:
			writeJSONError(w, http.StatusBadRequest, "index.query.default_field expects a field or an array of fields")
			return
		}
		for _, field := range fields {
			if strings.TrimSpace(field) == "" {
				writeJSONError(w, http.StatusBadRequest, "index.query.default_field contains an empty field name")
				return
			}
		}
		if p.savedobjects == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "index settings storage not configured")
			return
		}
		encoded, _ := json.Marshal(map[string][]string{defaultFieldSetting: fields})
		if err := p.savedobjects.Store.SetIndexMeta(extractIndex(r.URL.Path), savedobjects.IndexMeta{Settings: encoded}); err != nil {
			p.logger.Error("save log index default fields", "error", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to save index settings")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
}

func (p *Proxy) logTranslator(index string) *query.Translator {
	return p.logTranslatorWithFieldTypes(index, logFieldTypes(p.metadata.LogFields(index, p.logIndexMappings(index))))
}

func (p *Proxy) logTranslatorWithFieldTypes(index string, fieldTypes map[string]string, keywordSubfields ...string) *query.Translator {
	return p.translator.WithLogFields(p.logDefaultFields(index), fieldTypes, keywordSubfields...)
}

func (p *Proxy) logDefaultFields(index string) []string {
	var fields map[string][]string
	if p.savedobjects != nil {
		if settings := p.savedobjects.Store.IndexMeta(index).Settings; len(settings) > 0 {
			_ = json.Unmarshal(settings, &fields)
		}
	}
	return fields[defaultFieldSetting]
}
