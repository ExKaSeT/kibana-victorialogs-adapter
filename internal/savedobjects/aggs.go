package savedobjects

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// This file implements a subset of the Elasticsearch aggregation framework over
// BoltDB-stored documents, enough for Kibana's taskManager WorkloadAggregator
// and Discover field statistics: terms, missing, filter(s), range/date_range,
// date_histogram, histogram, and the cardinality/value_count/min/max/avg/sum
// metrics. Aggregations run over the full matched record set (not the hit page).

// computeAggregations evaluates an aggs tree over recs, returning the ES
// "aggregations" object, or nil when there are no aggregations.
func computeAggregations(aggs map[string]json.RawMessage, recs []Record) map[string]any {
	if len(aggs) == 0 {
		return nil
	}
	out := make(map[string]any, len(aggs))
	for name, def := range aggs {
		out[name] = evalAgg(def, recs)
	}
	return out
}

func evalAgg(def json.RawMessage, recs []Record) map[string]any {
	var node map[string]json.RawMessage
	if json.Unmarshal(def, &node) != nil {
		return map[string]any{}
	}
	var sub map[string]json.RawMessage
	if raw, ok := node["aggs"]; ok {
		_ = json.Unmarshal(raw, &sub)
	} else if raw, ok := node["aggregations"]; ok {
		_ = json.Unmarshal(raw, &sub)
	}

	for typ, params := range node {
		switch typ {
		case "aggs", "aggregations", "meta":
			continue
		case "terms":
			return termsAgg(params, sub, recs)
		case "missing":
			return bucketWithSub(missingRecords(params, recs), sub)
		case "filter":
			return bucketWithSub(filterRecords(params, recs), sub)
		case "filters":
			return filtersAgg(params, sub, recs)
		case "range", "date_range":
			return rangeAgg(params, sub, recs)
		case "date_histogram":
			return dateHistogramAgg(params, sub, recs)
		case "histogram":
			return histogramAgg(params, sub, recs)
		case "cardinality":
			return map[string]any{"value": cardinalityAgg(params, recs)}
		case "value_count":
			return map[string]any{"value": valueCountAgg(params, recs)}
		case "max", "min", "avg", "sum":
			return map[string]any{"value": metricAgg(typ, params, recs)}
		}
	}
	return map[string]any{}
}

func bucketWithSub(recs []Record, sub map[string]json.RawMessage) map[string]any {
	res := map[string]any{"doc_count": len(recs)}
	for name, val := range computeAggregations(sub, recs) {
		res[name] = val
	}
	return res
}

func aggField(params json.RawMessage) string {
	var p struct {
		Field string `json:"field"`
	}
	_ = json.Unmarshal(params, &p)
	return p.Field
}

func missingRecords(params json.RawMessage, recs []Record) []Record {
	field := aggField(params)
	var out []Record
	for _, r := range recs {
		if len(docFieldValues(r.Source, field)) == 0 {
			out = append(out, r)
		}
	}
	return out
}

func filterRecords(filter json.RawMessage, recs []Record) []Record {
	matcher, err := compileQuery(rawToMap(filter))
	if err != nil {
		return nil
	}
	var out []Record
	for _, r := range recs {
		if matcher(r) {
			out = append(out, r)
		}
	}
	return out
}

func filtersAgg(params json.RawMessage, sub map[string]json.RawMessage, recs []Record) map[string]any {
	var p struct {
		Filters map[string]json.RawMessage `json:"filters"`
	}
	_ = json.Unmarshal(params, &p)
	buckets := make(map[string]any, len(p.Filters))
	for name, fdef := range p.Filters {
		buckets[name] = bucketWithSub(filterRecords(fdef, recs), sub)
	}
	return map[string]any{"buckets": buckets}
}

func termsAgg(params json.RawMessage, sub map[string]json.RawMessage, recs []Record) map[string]any {
	var p struct {
		Field string `json:"field"`
		Size  int    `json:"size"`
	}
	_ = json.Unmarshal(params, &p)
	if p.Size <= 0 {
		p.Size = 10
	}
	groups := map[string][]Record{}
	for _, r := range recs {
		for _, v := range docFieldValues(r.Source, p.Field) {
			groups[v] = append(groups[v], r)
		}
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(groups[keys[i]]) != len(groups[keys[j]]) {
			return len(groups[keys[i]]) > len(groups[keys[j]])
		}
		return keys[i] < keys[j]
	})
	sumOther := 0
	if len(keys) > p.Size {
		for _, k := range keys[p.Size:] {
			sumOther += len(groups[k])
		}
		keys = keys[:p.Size]
	}
	buckets := make([]any, 0, len(keys))
	for _, k := range keys {
		b := map[string]any{"key": k, "doc_count": len(groups[k])}
		for name, val := range computeAggregations(sub, groups[k]) {
			b[name] = val
		}
		buckets = append(buckets, b)
	}
	return map[string]any{"doc_count_error_upper_bound": 0, "sum_other_doc_count": sumOther, "buckets": buckets}
}

func rangeAgg(params json.RawMessage, sub map[string]json.RawMessage, recs []Record) map[string]any {
	var p struct {
		Field  string `json:"field"`
		Ranges []struct {
			Key  string `json:"key"`
			From any    `json:"from"`
			To   any    `json:"to"`
		} `json:"ranges"`
	}
	_ = json.Unmarshal(params, &p)
	buckets := make([]any, 0, len(p.Ranges))
	for _, rg := range p.Ranges {
		var matched []Record
		for _, r := range recs {
			for _, v := range docFieldValues(r.Source, p.Field) {
				if inRange(v, rg.From, rg.To) {
					matched = append(matched, r)
					break
				}
			}
		}
		b := map[string]any{"doc_count": len(matched)}
		if rg.Key != "" {
			b["key"] = rg.Key
		}
		if rg.From != nil {
			b["from"] = rg.From
		}
		if rg.To != nil {
			b["to"] = rg.To
		}
		for name, val := range computeAggregations(sub, matched) {
			b[name] = val
		}
		buckets = append(buckets, b)
	}
	return map[string]any{"buckets": buckets}
}

func dateHistogramAgg(params json.RawMessage, sub map[string]json.RawMessage, recs []Record) map[string]any {
	var p struct {
		Field            string `json:"field"`
		FixedInterval    string `json:"fixed_interval"`
		CalendarInterval string `json:"calendar_interval"`
		Interval         string `json:"interval"`
		MinDocCount      int    `json:"min_doc_count"`
	}
	_ = json.Unmarshal(params, &p)
	ivStr := firstNonEmpty(p.FixedInterval, p.CalendarInterval, p.Interval)
	iv, ok := parseDuration(ivStr)
	if !ok || iv <= 0 {
		iv = time.Hour
	}
	groups := map[int64][]Record{}
	for _, r := range recs {
		for _, v := range docFieldValues(r.Source, p.Field) {
			if t, ok := parseTimeValue(v); ok {
				key := (t.UnixMilli() / iv.Milliseconds()) * iv.Milliseconds()
				groups[key] = append(groups[key], r)
				break
			}
		}
	}
	keys := sortedInt64Keys(groups)
	buckets := make([]any, 0, len(keys))
	for _, k := range keys {
		if len(groups[k]) < max1(p.MinDocCount) {
			continue
		}
		b := map[string]any{
			"key":           k,
			"key_as_string": time.UnixMilli(k).UTC().Format("2006-01-02T15:04:05.000Z"),
			"doc_count":     len(groups[k]),
		}
		for name, val := range computeAggregations(sub, groups[k]) {
			b[name] = val
		}
		buckets = append(buckets, b)
	}
	return map[string]any{"buckets": buckets}
}

func histogramAgg(params json.RawMessage, sub map[string]json.RawMessage, recs []Record) map[string]any {
	var p struct {
		Field       string  `json:"field"`
		Interval    float64 `json:"interval"`
		MinDocCount int     `json:"min_doc_count"`
	}
	_ = json.Unmarshal(params, &p)
	if p.Interval <= 0 {
		p.Interval = 1
	}
	groups := map[float64][]Record{}
	for _, r := range recs {
		vals := numericFieldValues(r, p.Field)
		if len(vals) == 0 {
			continue
		}
		key := float64(int64(vals[0]/p.Interval)) * p.Interval
		groups[key] = append(groups[key], r)
	}
	keys := sortedFloatKeys(groups)
	buckets := make([]any, 0, len(keys))
	for _, k := range keys {
		if len(groups[k]) < max1(p.MinDocCount) {
			continue
		}
		b := map[string]any{"key": k, "doc_count": len(groups[k])}
		for name, val := range computeAggregations(sub, groups[k]) {
			b[name] = val
		}
		buckets = append(buckets, b)
	}
	return map[string]any{"buckets": buckets}
}

func cardinalityAgg(params json.RawMessage, recs []Record) int {
	field := aggField(params)
	set := map[string]bool{}
	for _, r := range recs {
		for _, v := range docFieldValues(r.Source, field) {
			set[v] = true
		}
	}
	return len(set)
}

func valueCountAgg(params json.RawMessage, recs []Record) int {
	field := aggField(params)
	n := 0
	for _, r := range recs {
		n += len(docFieldValues(r.Source, field))
	}
	return n
}

func metricAgg(typ string, params json.RawMessage, recs []Record) any {
	field := aggField(params)
	var nums []float64
	for _, r := range recs {
		nums = append(nums, numericFieldValues(r, field)...)
	}
	if len(nums) == 0 {
		return nil
	}
	switch typ {
	case "max":
		m := nums[0]
		for _, n := range nums {
			if n > m {
				m = n
			}
		}
		return m
	case "min":
		m := nums[0]
		for _, n := range nums {
			if n < m {
				m = n
			}
		}
		return m
	case "sum":
		return sumFloats(nums)
	case "avg":
		return sumFloats(nums) / float64(len(nums))
	}
	return nil
}

// numericFieldValues returns numeric values for field. It computes the well-known
// taskManager runtime field overdueBySeconds = now - task.runAt (seconds) since
// the adapter cannot execute the painless runtime mapping.
func numericFieldValues(r Record, field string) []float64 {
	if field == "overdueBySeconds" {
		for _, v := range docFieldValues(r.Source, "task.runAt") {
			if t, ok := parseTimeValue(v); ok {
				return []float64{time.Since(t).Seconds()}
			}
		}
		return nil
	}
	var out []float64
	for _, v := range docFieldValues(r.Source, field) {
		if n, ok := parseNumber(v); ok {
			out = append(out, n)
		}
	}
	return out
}

// --- range/exists/match query matchers (used by the main query and filter aggs) ---

func compileRange(raw any) (matcherFn, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("range: object expected")
	}
	for field, condRaw := range m {
		cond, _ := condRaw.(map[string]any)
		f, c := field, cond
		return func(rec Record) bool {
			for _, v := range docFieldValues(rec.Source, f) {
				if rangeMatch(v, c) {
					return true
				}
			}
			return false
		}, nil
	}
	return matchAll, nil
}

func compileExists(raw any) (matcherFn, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("exists: object expected")
	}
	field, _ := m["field"].(string)
	return func(rec Record) bool {
		return len(docFieldValues(rec.Source, field)) > 0
	}, nil
}

func compileMatch(raw any) (matcherFn, error) {
	field, v, ok := firstFieldEntry(raw)
	if !ok {
		return matchAll, nil
	}
	want := fmt.Sprint(v)
	if obj, ok := v.(map[string]any); ok {
		if q, ok := obj["query"]; ok {
			want = fmt.Sprint(q)
		}
	}
	return func(rec Record) bool {
		return containsString(docFieldValues(rec.Source, field), want)
	}, nil
}

func rangeMatch(v string, cond map[string]any) bool {
	for op, bound := range cond {
		switch op {
		case "gte", "gt", "lte", "lt":
			cmp, ok := compareValues(v, bound)
			if !ok {
				return false
			}
			if (op == "gte" && cmp < 0) || (op == "gt" && cmp <= 0) ||
				(op == "lte" && cmp > 0) || (op == "lt" && cmp >= 0) {
				return false
			}
		}
	}
	return true
}

func inRange(v string, from, to any) bool {
	if from != nil {
		if cmp, ok := compareValues(v, from); !ok || cmp < 0 {
			return false
		}
	}
	if to != nil {
		if cmp, ok := compareValues(v, to); !ok || cmp >= 0 {
			return false
		}
	}
	return true
}

// compareValues compares v against bound numerically, falling back to time
// (RFC3339, epoch millis, or ES date-math). Returns -1/0/1 and whether comparable.
func compareValues(v string, bound any) (int, bool) {
	bs := fmt.Sprint(bound)
	if vn, ok := parseNumber(v); ok {
		if bn, ok := parseNumber(bs); ok {
			return sign(vn - bn), true
		}
	}
	if vt, ok := parseTimeValue(v); ok {
		if bt, ok := parseTimeValue(bs); ok {
			switch {
			case vt.Before(bt):
				return -1, true
			case vt.After(bt):
				return 1, true
			default:
				return 0, true
			}
		}
	}
	return 0, false
}

func parseNumber(s string) (float64, bool) {
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

func parseTimeValue(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05.000Z", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	if strings.HasPrefix(s, "now") {
		return parseDateMath(s), true
	}
	if ms, ok := parseNumber(s); ok && ms > 1e11 {
		return time.UnixMilli(int64(ms)).UTC(), true
	}
	return time.Time{}, false
}

func parseDateMath(s string) time.Time {
	now := time.Now().UTC()
	expr := strings.TrimPrefix(s, "now")
	if i := strings.IndexByte(expr, '/'); i >= 0 {
		expr = expr[:i]
	}
	if expr == "" {
		return now
	}
	sign := time.Duration(1)
	switch {
	case strings.HasPrefix(expr, "-"):
		sign, expr = -1, expr[1:]
	case strings.HasPrefix(expr, "+"):
		expr = expr[1:]
	default:
		return now
	}
	d, ok := parseDuration(expr)
	if !ok {
		return now
	}
	return now.Add(sign * d)
}

// parseDuration parses ES interval/date-math magnitudes including ms and d/w/M/y.
func parseDuration(expr string) (time.Duration, bool) {
	if expr == "" {
		return 0, false
	}
	if strings.HasSuffix(expr, "ms") {
		if ms, err := strconv.Atoi(strings.TrimSuffix(expr, "ms")); err == nil {
			return time.Duration(ms) * time.Millisecond, true
		}
		return 0, false
	}
	unit := expr[len(expr)-1]
	n, err := strconv.Atoi(expr[:len(expr)-1])
	if err != nil {
		return 0, false
	}
	day := 24 * time.Hour
	switch unit {
	case 's':
		return time.Duration(n) * time.Second, true
	case 'm':
		return time.Duration(n) * time.Minute, true
	case 'h', 'H':
		return time.Duration(n) * time.Hour, true
	case 'd':
		return time.Duration(n) * day, true
	case 'w':
		return time.Duration(n) * 7 * day, true
	case 'M':
		return time.Duration(n) * 30 * day, true
	case 'y':
		return time.Duration(n) * 365 * day, true
	default:
		return 0, false
	}
}

// --- small helpers ---

func recordsFromHits(hits []Hit) []Record {
	out := make([]Record, len(hits))
	for i, h := range hits {
		out[i] = Record{ID: h.ID, Source: h.Source, SeqNo: h.SeqNo, PrimaryTerm: h.PrimaryTerm}
	}
	return out
}

func rawToMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func sign(f float64) int {
	switch {
	case f < 0:
		return -1
	case f > 0:
		return 1
	default:
		return 0
	}
}

func sumFloats(nums []float64) float64 {
	s := 0.0
	for _, n := range nums {
		s += n
	}
	return s
}

func sortedInt64Keys(m map[int64][]Record) []int64 {
	keys := make([]int64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

func sortedFloatKeys(m map[float64][]Record) []float64 {
	keys := make([]float64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
