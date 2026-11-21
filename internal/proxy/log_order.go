package proxy

import (
	"cmp"
	"container/heap"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"example.com/kibana-victorialogs-adapter/internal/response"
)

type logGroup struct {
	kind logSortKind
	key  string
}

type orderedLogHit struct {
	hit   response.ESHit
	keys  []logSortValue
	group logGroup
	seq   int
}

type logHitWindow struct {
	list   []orderedLogHit
	fields []logSortField
	groups map[logGroup]int
	limit  int
}

func (h logHitWindow) Len() int { return len(h.list) }

func (h logHitWindow) Less(i, j int) bool {
	return h.compare(h.list[i], h.list[j]) > 0
}

func (h logHitWindow) Swap(i, j int) {
	h.list[i], h.list[j] = h.list[j], h.list[i]
	if h.groups != nil {
		h.groups[h.list[i].group] = i
		h.groups[h.list[j].group] = j
	}
}

func (h *logHitWindow) Push(x any) {
	row := x.(orderedLogHit)
	if h.groups != nil {
		h.groups[row.group] = len(h.list)
	}
	h.list = append(h.list, row)
}

func (h *logHitWindow) Pop() any {
	i := len(h.list) - 1
	row := h.list[i]
	delete(h.groups, row.group)
	h.list[i] = orderedLogHit{}
	h.list = h.list[:i]
	return row
}

func (h *logHitWindow) retain(row orderedLogHit) {
	if i, ok := h.groups[row.group]; ok {
		if h.compare(row, h.list[i]) < 0 {
			h.list[i] = row
			heap.Fix(h, i)
		}
		return
	}
	if len(h.list) < h.limit {
		heap.Push(h, row)
		return
	}
	if h.limit > 0 && h.compare(row, h.list[0]) < 0 {
		heap.Pop(h)
		heap.Push(h, row)
	}
}

func (h logHitWindow) compare(a, b orderedLogHit) int {
	for i, field := range h.fields {
		if c := compareLogSortValue(a.keys[i], b.keys[i], field); c != 0 {
			return c
		}
	}
	if len(h.fields) > 0 {
		if c := strings.Compare(a.hit.ID, b.hit.ID); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.seq, b.seq)
}

func compareLogSortValue(a, b logSortValue, field logSortField) int {
	if a.kind == logSortMissing || b.kind == logSortMissing {
		order := cmp.Compare(b.kind, a.kind)
		if string(field.missing) == `"_first"` {
			return -order
		}
		return order
	}
	order := cmp.Compare(a.kind, b.kind)
	if a.kind == b.kind {
		switch a.kind {
		case logSortNumber:
			order = a.number.Cmp(b.number)
		case logSortDate:
			order = a.date.Compare(b.date)
		case logSortString:
			order = strings.Compare(a.text, b.text)
		}
	}
	if field.desc {
		return -order
	}
	return order
}

func validateLogCursor(page logPage) error {
	if len(page.after) > 0 && len(page.after) != len(page.sort) {
		return fmt.Errorf("search_after has %d values for %d sort fields", len(page.after), len(page.sort))
	}
	for i, raw := range page.after {
		value, err := decodeLogSortValue(raw)
		if err != nil {
			return fmt.Errorf("invalid search_after at position %d: %w", i, err)
		}
		key, err := cursorLogSortValue(page.sort[i], value, logSortValue{})
		if err != nil {
			return err
		}
		if value != nil && key.kind == logSortMissing {
			return fmt.Errorf("invalid search_after for field %q", page.sort[i].field)
		}
	}
	return nil
}

// orderLogHits scans the matching rows once. Its heap retains only the best
// from+size rows (or groups for collapse), while total counts the full query.
func orderLogHits(page logPage, scan func(func(response.ESHit) error) error) ([]response.ESHit, int, error) {
	window := logHitWindow{fields: page.sort, limit: page.from + page.size}
	if page.collapse != "" {
		window.groups = make(map[logGroup]int)
	}
	cursor := make([]any, len(page.after))
	if err := validateLogCursor(page); err != nil {
		return nil, 0, err
	}
	for i, raw := range page.after {
		cursor[i], _ = decodeLogSortValue(raw)
	}
	total := 0
	if err := scan(func(hit response.ESHit) error {
		total++
		row := orderedLogHit{hit: hit, seq: total, keys: make([]logSortValue, len(page.sort))}
		for i, field := range page.sort {
			row.keys[i] = logHitSortKey(hit, field)
		}
		if len(cursor) > 0 && !isAfterLogCursor(row.keys, page.sort, cursor) {
			return nil
		}
		if page.collapse != "" {
			row.group = setLogCollapseField(&row.hit, page.collapse, page.collapseType)
		}
		window.retain(row)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	return window.page(page.from), total, nil
}

func (h logHitWindow) page(from int) []response.ESHit {
	slices.SortFunc(h.list, h.compare)
	rows := h.list[min(from, len(h.list)):]
	hits := make([]response.ESHit, 0, len(rows))
	for _, row := range rows {
		if len(row.keys) > 0 {
			row.hit.Sort = make([]any, len(row.keys))
			for i, k := range row.keys {
				row.hit.Sort[i] = k.output
			}
		}
		hits = append(hits, row.hit)
	}
	return hits
}

func isAfterLogCursor(keys []logSortValue, fields []logSortField, cursor []any) bool {
	for i, field := range fields {
		value, err := cursorLogSortValue(field, cursor[i], keys[i])
		if err != nil {
			return false
		}
		if c := compareLogSortValue(keys[i], value, field); c != 0 {
			return c > 0
		}
	}
	return false
}

func logHitSortKey(hit response.ESHit, field logSortField) logSortValue {
	var value any
	switch field.field {
	case "_doc", "_shard_doc":
		// VictoriaLogs assigns no Elasticsearch document ordinal. Use the
		// stable hit identity to produce a repeatable, JS-safe numeric key.
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(hit.Index + "\x00" + hit.ID))
		value = hash.Sum64() & (1<<53 - 1)
	case "_id":
		value = hit.ID
	case "_score":
		value = hit.Score
	default:
		value = logSourceField(hit.Source, field.field)
	}
	key := sourceLogSortValue(field, value)
	if key.kind == logSortMissing && len(field.missing) > 0 {
		missing, _ := decodeLogSortValue(field.missing)
		if missing != "_first" && missing != "_last" {
			return sourceLogSortValue(field, missing)
		}
	}
	return key
}

func logSourceField(source map[string]any, name string) any {
	if v, ok := source[name]; ok {
		return v
	}
	key, rest, nested := strings.Cut(name, ".")
	if parent, ok := source[key].(map[string]any); nested && ok {
		return logSourceField(parent, rest)
	}
	return nil
}

func setLogCollapseField(hit *response.ESHit, field, typ string) logGroup {
	value := sourceLogSortValue(logSortField{field: field, mappingType: typ}, logSourceField(hit.Source, field))
	if value.kind == logSortMissing {
		return logGroup{}
	}
	if hit.Fields == nil {
		hit.Fields = make(map[string][]any, 1)
	}
	hit.Fields[field] = []any{value.output}
	key := fmt.Sprint(value.output)
	if value.kind == logSortNumber {
		key = value.number.RatString()
	}
	return logGroup{kind: value.kind, key: key}
}
