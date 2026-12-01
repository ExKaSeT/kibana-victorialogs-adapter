package proxy

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"
)

type esqlColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func (p *esqlPlan) table(rows []map[string]any) ([]esqlColumn, [][]any) {
	for _, eval := range p.evals {
		for _, row := range rows {
			row[eval.alias] = eval.expr.eval(row)
		}
	}
	maps.Copy(p.types, prepareESQLStatsRows(rows, p.stats, p.statInput))
	order := p.columnOrder(rows)
	columns := make([]esqlColumn, 0, len(order))
	for _, name := range order {
		typ := esqlColumnType(p.types[name], rows, esFieldToVL(name))
		columns = append(columns, esqlColumn{Name: name, Type: typ})
	}
	values := make([][]any, 0, len(rows))
	for _, row := range rows {
		record := make([]any, len(columns))
		for i, column := range columns {
			record[i] = esqlCell(row[esFieldToVL(column.Name)], column.Type)
		}
		values = append(values, record)
	}
	return columns, values
}

func (p *esqlPlan) columnOrder(rows []map[string]any) []string {
	if len(p.keep) > 0 {
		return p.keep
	}
	names := make(map[string]bool)
	for name, typ := range p.types {
		if typ != "object" && typ != "nested" {
			names[name] = true
		}
	}
	for _, row := range rows {
		for key := range row {
			name := esqlOutName(key)
			switch key {
			case "_stream", "_stream_id":
				continue
			case "_time":
				if _, exists := p.types[name]; !exists {
					continue
				}
			}
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func esqlOutName(key string) string {
	if key == "_time" {
		return "@timestamp"
	}
	return key
}

func esqlColumnType(typ string, rows []map[string]any, key string) string {
	switch typ {
	case "date", "datetime":
		return "datetime"
	case "byte", "short", "integer":
		return "integer"
	case "half_float", "float", "double", "scaled_float":
		return "double"
	case "date_nanos", "long", "unsigned_long", "boolean", "ip", "text", "version", "geo_point", "geo_shape":
		return typ
	case "":
		for _, row := range rows {
			switch value := row[key].(type) {
			case bool:
				return "boolean"
			case json.Number:
				if _, err := value.Int64(); err == nil {
					return "long"
				}
				return "double"
			case float64:
				return "double"
			case string:
				return "keyword"
			}
		}
	}
	return "keyword"
}

func esqlCell(value any, typ string) any {
	if value == nil {
		return nil
	}
	switch typ {
	case "datetime", "date_nanos":
		raw, ok := value.(string)
		if !ok {
			return nil
		}
		if t, ok := parseLogSortDate(raw); ok {
			if typ == "datetime" {
				t = t.Truncate(time.Millisecond)
			}
			return t.Format(time.RFC3339Nano)
		}
		return nil
	case "boolean":
		if raw, ok := value.(string); ok {
			if parsed, err := strconv.ParseBool(raw); err == nil {
				return parsed
			}
			return nil
		}
		return value
	case "integer", "long", "unsigned_long", "double":
		return esqlMetricValue(value, typ)
	default:
		return value
	}
}

func dropESQLNullColumns(columns []esqlColumn, values [][]any) ([]esqlColumn, [][]any) {
	kept := make([]int, 0, len(columns))
	visible := make([]esqlColumn, 0, len(columns))
	for i, column := range columns {
		for _, row := range values {
			if row[i] != nil {
				kept = append(kept, i)
				visible = append(visible, column)
				break
			}
		}
	}
	filtered := make([][]any, len(values))
	for i, row := range values {
		filtered[i] = make([]any, len(kept))
		for j, k := range kept {
			filtered[i][j] = row[k]
		}
	}
	return visible, filtered
}
