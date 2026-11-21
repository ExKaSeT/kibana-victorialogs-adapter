package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

// ES|QL (POST /_query, /_query/async) is a separate piped query language, not
// ES Query DSL. This handler translates a minimal subset — FROM <index> and
// LIMIT n, plus the request body's Query DSL `filter` (the Discover time window)
// — to a VictoriaLogs query and returns an ES|QL {columns, values} table.
// Richer ES|QL (WHERE, STATS, EVAL, SORT, functions, …) is rejected with a typed
// unsupported_feature so the surface can grow incrementally without wrong data.

const (
	esqlDefaultLimit   = 100
	esqlScannerInitBuf = 64 * 1024
	esqlScannerMaxBuf  = 8 * 1024 * 1024
)

type esqlColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func (p *Proxy) handleESQL(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	var req struct {
		Query  string          `json:"query"`
		Filter json.RawMessage `json:"filter"`
	}
	_ = json.Unmarshal(body, &req)

	plan, err := parseESQLQuery(req.Query)
	if err != nil {
		p.incTranslationErrors(translationErrUnsupported)
		p.logUnsupported(r, err)
		writeTypedJSONError(w, http.StatusBadRequest, unsupportedFeatureType, err.Error())
		return
	}

	base, tr := esqlBase(req.Filter, p.translator)
	if plan.where != "" {
		base = combineESQL(base, plan.where)
	}
	// STATS turns the doc query into a VictoriaLogs stats pipeline; otherwise the
	// base filter selects rows directly. SORT appends a VL sort by.
	vlq := base
	if len(plan.statsCols) > 0 {
		vlq = buildStatsQuery(base, plan.statsGroups, plan.statsCols)
	}
	if plan.sortField != "" {
		vlq = fmt.Sprintf("%s | sort by (%s %s)", vlq, plan.sortField, plan.sortDir)
	}

	vlBody, err := p.vl.Query(r.Context(), vlq, tr.Start, tr.End, plan.limit)
	if err != nil {
		p.incBackendErrors(backendVL)
		writeTypedJSONError(w, http.StatusBadGateway, "status_exception", err.Error())
		return
	}
	defer vlBody.Close()

	rows, err := parseESQLRows(vlBody)
	if err != nil {
		writeTypedJSONError(w, http.StatusBadGateway, "status_exception", err.Error())
		return
	}
	applyESQLEvals(rows, plan.evals)
	cols, values := buildESQLTable(rows, plan.keep)
	resp := map[string]any{
		"is_running": false,
		"took":       0,
		"timed_out":  false,
		"columns":    cols,
		"values":     values,
	}
	// /_query/async wraps the result table in the async envelope, mirroring the
	// _async_search shape (start/expiration millis) plus the ES|QL async id that
	// Kibana parses (a missing id tripped its renderer with "starts­With").
	if strings.HasSuffix(r.URL.Path, "/async") {
		now := time.Now().UnixMilli()
		resp = map[string]any{
			"id":                        fmt.Sprintf("%x", now),
			"is_running":                false,
			"is_partial":                false,
			"start_time_in_millis":      now,
			"expiration_time_in_millis": now + 60000,
			"completion_status":         http.StatusOK,
			"response":                  resp,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// esqlPlan is the parsed ES|QL query: a row LIMIT, an optional WHERE filter
// (LogsQL), and an optional STATS aggregation (metric columns + group fields).
// A non-empty statsCols makes it a stats query; otherwise it is a doc query.
type esqlPlan struct {
	limit       int
	where       string
	sortField   string // VL field to sort by; empty → no sort
	sortDir     string // asc | desc
	statsCols   []string
	statsGroups []string
	evals       []esqlEval
	keep        []string // KEEP projection (output field names); empty → all columns
}

// parseESQLQuery extracts a LIMIT, an optional WHERE clause (LogsQL), and an
// optional STATS aggregation from an ES|QL query. FROM sets the source, LIMIT
// caps rows, WHERE filters, STATS aggregates; any other pipe stage returns an
// UnsupportedFeatureError so the request fails loudly (no partial translation).
func parseESQLQuery(q string) (*esqlPlan, error) {
	plan := &esqlPlan{limit: esqlDefaultLimit}
	for _, stage := range strings.Split(strings.TrimSpace(q), "|") {
		stage = strings.TrimSpace(stage)
		if stage == "" {
			continue
		}
		fields := strings.Fields(stage)
		cmd := strings.ToUpper(fields[0])
		rest := strings.TrimSpace(strings.TrimPrefix(stage, fields[0]))
		switch cmd {
		case "FROM":
			// Index name is a label here; the VL query targets the time window.
		case "LIMIT":
			if len(fields) >= 2 {
				if n, err := strconv.Atoi(fields[1]); err == nil && n >= 0 {
					plan.limit = n
				}
			}
		case "WHERE":
			w, err := translateESQLWhere(rest)
			if err != nil {
				return nil, err
			}
			plan.where = combineESQL(plan.where, w)
		case "STATS":
			cols, groups, err := parseESQLStats(rest)
			if err != nil {
				return nil, err
			}
			plan.statsCols = cols
			plan.statsGroups = groups
		case "EVAL":
			ev, err := parseESQLEval(rest)
			if err != nil {
				return nil, err
			}
			plan.evals = append(plan.evals, *ev)
		case "KEEP":
			for _, f := range splitTopLevel(rest, ',') {
				if f = strings.TrimSpace(f); f != "" {
					plan.keep = append(plan.keep, f)
				}
			}
		case "SORT":
			parts := strings.Fields(rest)
			if len(parts) == 0 {
				return nil, esqlUnsupported("sort", "ES|QL SORT needs a field")
			}
			plan.sortField = esFieldToVL(parts[0])
			plan.sortDir = "asc"
			if len(parts) >= 2 {
				plan.sortDir = strings.ToLower(parts[1])
			}
		default:
			return nil, &query.UnsupportedFeatureError{
				Kind:    query.KindQuery,
				Feature: "esql:" + strings.ToLower(fields[0]),
				Reason:  "ES|QL " + cmd + " is not yet translated; only FROM, WHERE, STATS, SORT, EVAL, KEEP, and LIMIT are supported",
			}
		}
	}
	return plan, nil
}

// esqlBase translates the ES|QL request's Query DSL `filter` (the Discover time
// window) to a LogsQL base plus the time range to pass to VictoriaLogs. An empty
// filter queries all documents.
func esqlBase(filter json.RawMessage, tr *query.Translator) (string, query.TimeRange) {
	if len(bytes.TrimSpace(filter)) == 0 {
		return "*", query.TimeRange{}
	}
	wrapped := []byte(`{"query":` + string(filter) + `}`)
	stripped, tr2, _ := query.ExtractTimeRange(wrapped)
	base, err := tr.Translate(stripped)
	if errors.Is(err, query.ErrMatchNone) {
		return "NOT *", tr2
	}
	if err != nil || base == "" {
		base = "*"
	}
	return base, tr2
}

// parseESQLRows reads VictoriaLogs NDJSON into a slice of field maps.
func parseESQLRows(r io.Reader) ([]map[string]any, error) {
	var rows []map[string]any
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, esqlScannerInitBuf), esqlScannerMaxBuf)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, err
		}
		rows = append(rows, entry)
	}
	return rows, sc.Err()
}

// applyESQLEvals computes each EVAL alias in-proxy (VictoriaLogs cannot) and
// adds the resulting column to every row.
func applyESQLEvals(rows []map[string]any, evals []esqlEval) {
	for _, ev := range evals {
		for _, row := range rows {
			row[ev.alias] = ev.expr.eval(row)
		}
	}
}

// buildESQLTable renders rows as an ES|QL table: a column schema (name +
// best-effort type) and a row-major value matrix. _time is surfaced as @timestamp.
// When keep is non-empty, only those output columns are emitted, in that order.
func buildESQLTable(rows []map[string]any, keep []string) ([]esqlColumn, [][]any) {
	order := make([]string, 0, 16)
	seen := make(map[string]bool, 16)
	for _, row := range rows {
		for k := range row {
			if isVLESQLInternal(k) {
				continue // VL-internal fields (_stream, _stream_id) are not ES fields
			}
			if !seen[k] {
				seen[k] = true
				order = append(order, k)
			}
		}
	}
	// KEEP projection: restrict (and reorder) to the requested output columns.
	if len(keep) > 0 {
		rawByName := make(map[string]string, len(order))
		for _, k := range order {
			rawByName[esqlOutName(k)] = k
		}
		selected := make([]string, 0, len(keep))
		for _, name := range keep {
			if raw, ok := rawByName[name]; ok {
				selected = append(selected, raw)
			}
		}
		order = selected
	}
	cols := make([]esqlColumn, 0, len(order))
	for _, k := range order {
		name := k
		if k == "_time" {
			name = "@timestamp"
		}
		cols = append(cols, esqlColumn{Name: name, Type: esqlType(k, name, rows)})
	}
	values := make([][]any, 0, len(rows))
	for _, row := range rows {
		vals := make([]any, len(order))
		for i, k := range order {
			vals[i] = row[k]
		}
		values = append(values, vals)
	}
	return cols, values
}

// isVLESQLInternal reports VictoriaLogs-internal fields that are not real ES
// document fields and so should not appear in an ES|QL result table.
func isVLESQLInternal(field string) bool {
	return field == "_stream" || field == "_stream_id"
}

// esqlOutName maps a raw VL field key to its ES|QL output column name.
func esqlOutName(k string) string {
	if k == "_time" {
		return "@timestamp"
	}
	return k
}

func esqlType(k, name string, rows []map[string]any) string {
	if name == "@timestamp" {
		return "date"
	}
	for _, row := range rows {
		if v, ok := row[k]; ok && v != nil {
			switch v.(type) {
			case bool:
				return "boolean"
			case float64:
				return "double"
			case string:
				return "keyword"
			}
		}
	}
	return "keyword"
}
