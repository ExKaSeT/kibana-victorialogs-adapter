package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

const maxLogResultWindow = 10_000

type logSortField struct {
	field       string
	desc        bool
	format      string
	numericType string
	mappingType string
	missing     json.RawMessage
}

type logPage struct {
	from, size   int
	sort         []logSortField
	after        []json.RawMessage
	collapse     string
	collapseType string
}

func (p logPage) requiresOrdering() bool {
	return p.from > 0 || len(p.sort) > 0 || p.collapse != ""
}

func parseLogPage(r *http.Request, body []byte) (logPage, error) {
	var request struct {
		From     int               `json:"from"`
		Size     *int              `json:"size"`
		Sort     json.RawMessage   `json:"sort"`
		After    []json.RawMessage `json:"search_after"`
		Collapse *struct {
			Field     string          `json:"field"`
			InnerHits json.RawMessage `json:"inner_hits"`
		} `json:"collapse"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		return logPage{}, fmt.Errorf("parse search options: %w", err)
	}
	p := logPage{from: request.From, size: defaultSearchSize, after: request.After}
	if request.Size != nil {
		p.size = *request.Size
	}
	if err := p.applyWindowParams(r); err != nil {
		return p, err
	}
	fields, err := parseLogSort(request.Sort)
	if err != nil {
		return p, err
	}
	p.sort = fields
	if request.Collapse != nil {
		p.collapse = request.Collapse.Field
		if p.collapse == "" || len(request.Collapse.InnerHits) > 0 {
			return p, fmt.Errorf("collapse requires a field and supports a single hit per group")
		}
	}
	return p, p.validateCursorShape()
}

func (p *logPage) applyWindowParams(r *http.Request) error {
	params := r.URL.Query()
	for _, option := range []struct {
		key   string
		value *int
	}{{"from", &p.from}, {"size", &p.size}} {
		if params.Has(option.key) {
			n, err := strconv.Atoi(params.Get(option.key))
			if err != nil {
				return fmt.Errorf("[%s] parameter must be an integer", option.key)
			}
			*option.value = n
		}
		if n := *option.value; n < 0 {
			return fmt.Errorf("[%s] parameter cannot be negative but was [%d]", option.key, n)
		}
	}
	if p.from > maxLogResultWindow || p.size > maxLogResultWindow-p.from {
		//nolint:staticcheck // Preserve the Elasticsearch-compatible error message.
		return fmt.Errorf("Result window is too large, from + size must be less than or equal to: [%d] but was [%d]",
			maxLogResultWindow, uint64(p.from)+uint64(p.size))
	}
	return nil
}

func (p logPage) validateCursorShape() error {
	if len(p.after) == 0 {
		return nil
	}
	if p.from != 0 || len(p.sort) != len(p.after) {
		return fmt.Errorf("search_after requires from=0 and one value per sort field")
	}
	if p.collapse != "" && (len(p.sort) != 1 || p.sort[0].field != p.collapse) {
		return fmt.Errorf("search_after with collapse requires sorting only by the collapse field")
	}
	return nil
}

func parseLogSort(raw json.RawMessage) ([]logSortField, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		items = []json.RawMessage{raw}
	}
	fields := make([]logSortField, 0, len(items))
	for _, item := range items {
		field, err := parseLogSortField(item)
		if err != nil {
			return nil, err
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func parseLogSortField(raw json.RawMessage) (logSortField, error) {
	var field string
	if json.Unmarshal(raw, &field) == nil && field != "" {
		return logSortField{field: field, desc: field == "_score"}, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 1 {
		return logSortField{}, fmt.Errorf("expected a single field per sort item")
	}
	for name, options := range fields {
		if strings.TrimSpace(name) == "" || name == "_script" || name == "_geo_distance" {
			return logSortField{}, fmt.Errorf("unsupported sort field %q", name)
		}
		return parseLogSortOptions(name, options)
	}
	return logSortField{}, fmt.Errorf("missing sort field")
}

func parseLogSortOptions(field string, raw json.RawMessage) (logSortField, error) {
	var options struct {
		Order       string          `json:"order"`
		Format      string          `json:"format"`
		NumericType string          `json:"numeric_type"`
		Missing     json.RawMessage `json:"missing"`
	}
	if err := json.Unmarshal(raw, &options.Order); err != nil {
		if err := json.Unmarshal(raw, &options); err != nil {
			return logSortField{}, fmt.Errorf("invalid sort options for %q: %w", field, err)
		}
	}
	if options.Order != "" && options.Order != "asc" && options.Order != "desc" {
		return logSortField{}, fmt.Errorf("invalid sort order %q for %q", options.Order, field)
	}
	switch options.NumericType {
	case "", "long", "double", "date", "date_nanos":
	default:
		return logSortField{}, fmt.Errorf("unsupported numeric_type %q for %q", options.NumericType, field)
	}
	return logSortField{
		field: field, desc: options.Order == "desc" || options.Order == "" && field == "_score",
		format: options.Format, numericType: options.NumericType, missing: options.Missing,
	}, nil
}
