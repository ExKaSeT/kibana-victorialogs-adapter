package response

import (
	"cmp"
	"container/heap"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type compositeSource struct {
	name, field, fieldType string
	descending, missing    bool
	missingOrder           string
}

func compositeSources(spec AggSpecInfo) []compositeSource {
	raw, _ := spec.Raw["sources"].([]any)
	sources := make([]compositeSource, 0, len(raw))
	for _, entry := range raw {
		source, _ := entry.(map[string]any)
		for name, definition := range source {
			kind, _ := definition.(map[string]any)
			params, _ := kind["terms"].(map[string]any)
			field, _ := params["field"].(string)
			if field == "" {
				continue
			}
			missing, _ := params["missing_bucket"].(bool)
			missingOrder, _ := params["missing_order"].(string)
			sources = append(sources, compositeSource{
				name: name, field: spec.backendGroupField(field), fieldType: spec.CompositeTypes[field],
				descending: params["order"] == "desc", missing: missing, missingOrder: missingOrder,
			})
		}
	}
	return sources
}

type compositeGroup struct {
	key   string
	tuple []any
	count int64
}

// compositePage retains only the first requested keys after the cursor. Its
// worst key can only improve, so a discarded key can never re-enter the page.
type compositePage struct {
	limit   int
	sources []compositeSource
	groups  map[string]*compositeGroup
	heap    []*compositeGroup
}

func (p compositePage) Len() int { return len(p.heap) }

func (p compositePage) Less(i, j int) bool {
	return compareCompositeTuple(p.heap[i].tuple, p.heap[j].tuple, p.sources) > 0
}

func (p compositePage) Swap(i, j int) { p.heap[i], p.heap[j] = p.heap[j], p.heap[i] }

func (p *compositePage) Push(x any) { p.heap = append(p.heap, x.(*compositeGroup)) }

func (p *compositePage) Pop() any {
	last := len(p.heap) - 1
	group := p.heap[last]
	p.heap[last] = nil
	p.heap = p.heap[:last]
	return group
}

func (p *compositePage) add(tuple []any, count int64) {
	encoded, _ := json.Marshal(tuple)
	key := string(encoded)
	if group, exists := p.groups[key]; exists {
		group.count += count
		return
	}
	if p.Len() == p.limit {
		if compareCompositeTuple(tuple, p.heap[0].tuple, p.sources) >= 0 {
			return
		}
		worst := heap.Pop(p).(*compositeGroup)
		delete(p.groups, worst.key)
	}
	group := &compositeGroup{key: key, tuple: slices.Clone(tuple), count: count}
	p.groups[key] = group
	heap.Push(p, group)
}

func (f *aggFormatter) formatCompositePage(rows []AggRow, spec AggSpecInfo) map[string]any {
	sources := compositeSources(spec)
	limit := spec.Size
	if limit <= 0 {
		limit = 10
	}
	page := compositePage{limit: limit, sources: sources, groups: make(map[string]*compositeGroup)}
	cursor := compositeCursor(spec.Raw, sources)
	for _, row := range rows {
		if f.stopped() {
			return nil
		}
		f.forEachCompositeKey(row, sources, cursor, limit, func(tuple []any) {
			page.add(tuple, row.Count)
		})
	}
	if f.stoppedNow() {
		return nil
	}
	return page.response(f)
}

func (p *compositePage) response(f *aggFormatter) map[string]any {
	slices.SortFunc(p.heap, func(left, right *compositeGroup) int {
		return compareCompositeTuple(left.tuple, right.tuple, p.sources)
	})
	buckets := make([]map[string]any, 0, p.Len())
	var after map[string]any
	for _, group := range p.heap {
		if f.stopped() {
			return nil
		}
		key := make(map[string]any, len(p.sources))
		for i, source := range p.sources {
			key[source.name] = group.tuple[i]
		}
		buckets = append(buckets, map[string]any{"key": key, "doc_count": group.count})
		after = key
	}
	result := map[string]any{"buckets": buckets}
	if after != nil {
		result["after_key"] = after
	}
	return result
}

func compositeCursor(raw map[string]any, sources []compositeSource) []any {
	after, _ := raw["after"].(map[string]any)
	if len(after) == 0 {
		return nil
	}
	cursor := make([]any, len(sources))
	for i, source := range sources {
		cursor[i] = typedCompositeValue(after[source.name], source.fieldType)
	}
	return cursor
}

func (f *aggFormatter) forEachCompositeKey(row AggRow, sources []compositeSource, cursor []any, limit int, visit func([]any)) {
	if len(sources) == 0 {
		return
	}
	columns := make([][]any, len(sources))
	for i, source := range sources {
		if f.stopped() {
			return
		}
		columns[i] = f.compositeValues(row.Fields[source.field], source)
		if len(columns[i]) == 0 {
			return
		}
		slices.SortFunc(columns[i], func(left, right any) int {
			return compareCompositeValue(left, right, source)
		})
	}
	product := compositeProduct{
		columns: columns, sources: sources, cursor: cursor, tuple: make([]any, len(columns)),
		remaining: limit, visit: visit, formatter: f,
	}
	product.walk(0, cursor != nil)
}

type compositeProduct struct {
	columns       [][]any
	sources       []compositeSource
	cursor, tuple []any
	remaining     int
	visit         func([]any)
	formatter     *aggFormatter
}

// Each tuple's page-sized prefix suffices. Every discarded key has at
// least a full page of distinct smaller keys from that same raw tuple.
func (p *compositeProduct) walk(i int, cursorPrefix bool) {
	if p.formatter.stopped() {
		p.remaining = 0
		return
	}
	if i == len(p.columns) {
		if !cursorPrefix {
			p.visit(p.tuple)
			p.remaining--
		}
		return
	}
	values := p.columns[i]
	start := 0
	if cursorPrefix {
		start, _ = slices.BinarySearchFunc(values, p.cursor[i], func(value, cursor any) int {
			return compareCompositeValue(value, cursor, p.sources[i])
		})
	}
	for j := start; j < len(values) && p.remaining > 0; j++ {
		value := values[j]
		p.tuple[i] = value
		same := cursorPrefix && compareCompositeValue(value, p.cursor[i], p.sources[i]) == 0
		p.walk(i+1, same)
	}
}

func (f *aggFormatter) compositeValues(raw any, source compositeSource) []any {
	values := []any{raw}
	if text, ok := raw.(string); ok && strings.HasPrefix(text, "[") && json.Valid([]byte(text)) {
		// VictoriaLogs represents both JSON arrays and identical literal
		// strings as strings. Treat valid arrays as multiple source values.
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		_ = decoder.Decode(&values)
	}
	out := make([]any, 0, len(values))
	distinct := make(map[any]struct{}, len(values))
	for _, rawValue := range values {
		if f.stopped() {
			return nil
		}
		value := typedCompositeValue(rawValue, source.fieldType)
		if _, exists := distinct[value]; value != nil && !exists {
			out = append(out, value)
			distinct[value] = struct{}{}
		}
	}
	if len(out) == 0 && source.missing {
		return []any{nil}
	}
	return out
}

func typedCompositeValue(value any, fieldType string) any {
	switch value.(type) {
	case string, float64, json.Number, bool:
	default:
		return nil
	}
	raw := fmt.Sprint(value)
	switch fieldType {
	case "byte", "short", "integer", "long":
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	case "unsigned_long":
		if n, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return n
		}
	case "half_float", "float", "double", "scaled_float":
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			if n == 0 {
				return float64(0)
			}
			return finiteOrNil(n)
		}
	case "boolean":
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	case "date", "date_nanos":
		return compositeDateValue(raw)
	default:
		return raw
	}
	return nil
}

func compositeDateValue(raw string) any {
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", time.DateOnly} {
		if date, err := time.Parse(layout, raw); err == nil {
			return date.UnixMilli()
		}
	}
	return nil
}

func compareCompositeTuple(left, right []any, sources []compositeSource) int {
	for i, source := range sources {
		order := compareCompositeValue(left[i], right[i], source)
		if order != 0 {
			return order
		}
	}
	return 0
}

func compareCompositeValue(a, b any, source compositeSource) int {
	if a == nil || b == nil {
		if a == b {
			return 0
		}
		order := -1
		if source.missingOrder == "last" || source.missingOrder != "first" && source.descending {
			order = 1
		}
		if a == nil {
			return order
		}
		return -order
	}
	order := 0
	switch value := a.(type) {
	case int64:
		order = cmp.Compare(value, b.(int64))
	case uint64:
		order = cmp.Compare(value, b.(uint64))
	case float64:
		order = cmp.Compare(value, b.(float64))
	case bool:
		order = strings.Compare(strconv.FormatBool(value), strconv.FormatBool(b.(bool)))
	case string:
		order = strings.Compare(value, b.(string))
	}
	if source.descending {
		return -order
	}
	return order
}
