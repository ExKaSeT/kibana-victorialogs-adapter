package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

type esqlRequest struct {
	Query  string           `json:"query"`
	Filter json.RawMessage  `json:"filter"`
	Params []map[string]any `json:"params"`
}

func (p *Proxy) handleESQL(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	req, params, err := decodeESQLRequest(r.Body)
	if err != nil {
		writeTypedJSONError(w, http.StatusBadRequest, "x_content_parse_exception", err.Error())
		return
	}
	stages, index, err := parseESQLSource(req.Query)
	if err != nil {
		p.writeESQLError(w, r, err)
		return
	}
	if t, ok := p.tenants.Resolve(index); ok {
		r = r.WithContext(tenant.NewContext(r.Context(), t))
	}
	mappings := p.logIndexMappings(index)
	fieldsByIndex, err := p.metadata.LogFields(r.Context(), index, mappings)
	if err != nil {
		p.writeSearchFailure(w, r, err)
		return
	}
	fieldTypes := logFieldTypes(fieldsByIndex)
	if len(mappings) == 0 && fieldTypes["@timestamp"] == "" {
		fieldTypes["@timestamp"] = "date"
	}
	base, window, err := esqlBase(req.Filter, query.NewESQLFilter(p.logDefaultFields(index), fieldTypes))
	if err != nil {
		p.writeESQLError(w, r, err)
		return
	}
	plan, err := compileESQL(stages, base, fieldTypes, params)
	if err != nil {
		p.writeESQLError(w, r, err)
		return
	}
	rows, err := p.executeESQL(r, plan, window)
	if err != nil {
		p.incBackendErrors(backendVL)
		writeTypedJSONError(w, http.StatusBadGateway, "status_exception", err.Error())
		return
	}
	columns, values := plan.table(rows)
	writeESQLResponse(w, r, columns, values, time.Since(started).Milliseconds())
}

func decodeESQLRequest(body io.Reader) (esqlRequest, map[string]any, error) {
	var req esqlRequest
	if body == nil {
		return req, nil, io.EOF
	}
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	if err := decoder.Decode(&req); err != nil {
		return req, nil, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return req, nil, errors.New("expected a single ES|QL request object")
	}
	params := make(map[string]any, len(req.Params))
	for _, entry := range req.Params {
		if len(entry) != 1 {
			return req, nil, errors.New("expected one named parameter per entry")
		}
		for name, value := range entry {
			if _, exists := params[name]; exists {
				return req, nil, fmt.Errorf("duplicate ES|QL parameter %q", name)
			}
			params[name] = value
		}
	}
	return req, params, nil
}

func (p *Proxy) writeESQLError(w http.ResponseWriter, r *http.Request, err error) {
	var syntax esqlSyntaxError
	if errors.As(err, &syntax) {
		writeTypedJSONError(w, http.StatusBadRequest, "parsing_exception", err.Error())
		return
	}
	p.incTranslationErrors(translationErrUnsupported)
	p.logUnsupported(r, err)
	writeTypedJSONError(w, http.StatusBadRequest, unsupportedFeatureType, err.Error())
}

func esqlBase(filter json.RawMessage, tr *query.Translator) (string, query.TimeRange, error) {
	if len(filter) == 0 || bytes.Equal(filter, []byte("null")) {
		return "*", query.TimeRange{}, nil
	}
	wrapped := []byte(`{"query":` + string(filter) + `}`)
	stripped, window, err := query.ExtractTimeRange(wrapped)
	if err != nil {
		return "", window, err
	}
	base, err := tr.Translate(stripped)
	if errors.Is(err, query.ErrMatchNone) {
		return "NOT *", window, nil
	}
	return base, window, err
}

func (p *Proxy) executeESQL(r *http.Request, plan *esqlPlan, window query.TimeRange) ([]map[string]any, error) {
	if plan.empty {
		return nil, nil
	}
	body, err := p.vl.Query(r.Context(), strings.Join(plan.pipes, " | "), window.Start, window.End, 0)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return parseESQLRows(body)
}

func parseESQLRows(r io.Reader) ([]map[string]any, error) {
	var rows []map[string]any
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.UseNumber()
		if err := decoder.Decode(&row); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, scanner.Err()
}

func writeESQLResponse(w http.ResponseWriter, r *http.Request, columns []esqlColumn, values [][]any, took int64) {
	response := map[string]any{"took": took, "is_partial": false}
	if strings.HasSuffix(r.URL.Path, "/async") {
		response["is_running"] = false
	}
	drop := r.URL.Query()
	if drop.Has("drop_null_columns") && drop.Get("drop_null_columns") != "false" {
		response["all_columns"] = columns
		columns, values = dropESQLNullColumns(columns, values)
	}
	response["columns"], response["values"] = columns, values
	writeJSON(w, http.StatusOK, response)
}
