package response

import "fmt"

// formatCondBuckets renders a conditional-bucket agg. Buckets are defined by
// per-bucket filters rather than field values, so each reads its own VL result
// set (keyed by path + the bucket's combined cond) and recurses children under
// that cond.
func (f *aggFormatter) formatCondBuckets(results map[string][]AggRow, spec AggSpecInfo, path []string, filter map[string]string) any {
	switch spec.Kind {
	case "filter", "missing":
		return f.condSingleBucket(results, spec, path, filter)
	case "filters", "adjacency_matrix":
		return f.condKeyedBuckets(results, spec, path, filter)
	}
	return f.condRangeBuckets(results, spec, path, filter)
}

// condSingleBucket handles "filter" and "missing": one bucket with doc_count and
// nested aggs, no buckets array.
func (f *aggFormatter) condSingleBucket(results map[string][]AggRow, spec AggSpecInfo, path []string, filter map[string]string) map[string]any {
	if len(spec.Conds) == 0 {
		return map[string]any{"doc_count": 0}
	}
	cond := spec.Conds[0]
	rows := f.matchingRows(results[discKey(path, cond)], filter)
	row, count := f.firstRow(rows)
	out := map[string]any{"doc_count": count}
	for k, v := range f.condChildAggs(results, spec, path, cond, filter, row) {
		out[k] = v
	}
	return out
}

// condKeyedBuckets handles "filters"/"adjacency_matrix": an object of named buckets.
func (f *aggFormatter) condKeyedBuckets(results map[string][]AggRow, spec AggSpecInfo, path []string, filter map[string]string) map[string]any {
	buckets := map[string]any{}
	for i, cond := range spec.Conds {
		if f.stopped() {
			return nil
		}
		rows := f.matchingRows(results[discKey(path, cond)], filter)
		row, count := f.firstRow(rows)
		buckets[spec.CondLabels[i]] = f.condBucketMap(results, spec, path, cond, filter, count, row)
	}
	return map[string]any{"buckets": buckets}
}

// condRangeBuckets handles "range"/"date_range"/"ip_range": an ordered array of
// buckets carrying key/from/to plus nested aggs.
func (f *aggFormatter) condRangeBuckets(results map[string][]AggRow, spec AggSpecInfo, path []string, filter map[string]string) map[string]any {
	ranges := rangeSpecs(spec)
	out := make([]map[string]any, 0, len(spec.Conds))
	for i, cond := range spec.Conds {
		if f.stopped() {
			return nil
		}
		rows := f.matchingRows(results[discKey(path, cond)], filter)
		row, count := f.firstRow(rows)
		bucket := f.condBucketMap(results, spec, path, cond, filter, count, row)
		if i < len(ranges) {
			for k, v := range rangeBucketKey(ranges[i]) {
				bucket[k] = v
			}
		}
		if bucket["key"] == nil {
			bucket["key"] = spec.CondLabels[i]
		}
		out = append(out, bucket)
	}
	return map[string]any{"buckets": out}
}

// condBucketMap builds a bucket body (doc_count + nested aggs) for one cond.
func (f *aggFormatter) condBucketMap(results map[string][]AggRow, spec AggSpecInfo, path []string, cond string, filter map[string]string, count int64, row map[string]any) map[string]any {
	out := map[string]any{"doc_count": count}
	for k, v := range f.condChildAggs(results, spec, path, cond, filter, row) {
		out[k] = v
	}
	return out
}

// condChildAggs renders a cond bucket's children: metrics read from the bucket's
// own row; bucket children recurse under this cond as the discriminator.
func (f *aggFormatter) condChildAggs(results map[string][]AggRow, spec AggSpecInfo, path []string, cond string, filter map[string]string, row map[string]any) map[string]any {
	aggs := map[string]any{}
	for _, sub := range spec.SubAggs {
		if f.stopped() {
			return nil
		}
		if isPipelineAggKind(sub.Kind) {
			continue
		}
		if metricAggKinds[sub.Kind] {
			aggs[sub.Name] = f.metricValue(sub, row)
			continue
		}
		aggs[sub.Name] = f.formatAggNode(results, sub, path, cond, filter)
	}
	return aggs
}

func (f *aggFormatter) firstRow(rows []AggRow) (map[string]any, int64) {
	var count int64
	for _, r := range rows {
		if f.stopped() {
			return nil, 0
		}
		count += r.Count
		if r.Fields != nil {
			return r.Fields, count
		}
	}
	return nil, count
}

// rangeSpecs extracts the raw range entries the planner bucketed.
func rangeSpecs(spec AggSpecInfo) []map[string]any {
	raw, _ := spec.Raw["ranges"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if rm, ok := r.(map[string]any); ok {
			out = append(out, rm)
		}
	}
	return out
}

// rangeBucketKey renders the ES key/from/to fields for one range entry.
func rangeBucketKey(rm map[string]any) map[string]any {
	out := map[string]any{}
	if k, ok := rm["key"].(string); ok && k != "" {
		out["key"] = k
	}
	if v, ok := rm["from"]; ok {
		out["from"] = v
	}
	if v, ok := rm["to"]; ok {
		out["to"] = v
	}
	return out
}

// formatGlobalBucket renders a "global" agg: one bucket spanning all documents.
func (f *aggFormatter) formatGlobalBucket(results map[string][]AggRow, spec AggSpecInfo, path []string) map[string]any {
	rows := results[discKey(path, spec.GroupPart)]
	row, count := f.firstRow(rows)
	out := map[string]any{"doc_count": count}
	for _, sub := range spec.SubAggs {
		if f.stopped() {
			return nil
		}
		if isPipelineAggKind(sub.Kind) || metricAggKinds[sub.Kind] {
			if metricAggKinds[sub.Kind] {
				out[sub.Name] = f.metricValue(sub, row)
			}
			continue
		}
		out[sub.Name] = f.formatAggNode(results, sub, path, spec.GroupPart, nil)
	}
	return out
}

// formatComposite renders a composite agg: buckets keyed by a per-source value
// object, with after_key taken from the last row.
func (f *aggFormatter) formatComposite(results map[string][]AggRow, spec AggSpecInfo, path []string, disc string, filter map[string]string) map[string]any {
	parts := append(append([]string{}, path...), spec.GroupPart)
	rows := f.matchingRows(results[discKey(parts, disc)], filter)
	if len(spec.SubAggs) == 0 {
		return f.formatCompositePage(rows, spec)
	}
	fields := stringsSplit(spec.GroupPart)
	out := make([]map[string]any, 0, len(rows))
	var after map[string]any
	for _, r := range rows {
		if f.stopped() {
			return nil
		}
		key := map[string]any{}
		for i, f := range fields {
			if i < len(fields) {
				key[compositeSourceName(spec, i)] = r.Fields[spec.backendGroupField(f)]
			}
		}
		bucket := map[string]any{"key": key, "doc_count": r.Count}
		for _, sub := range spec.SubAggs {
			if f.stopped() {
				return nil
			}
			if isPipelineAggKind(sub.Kind) {
				continue
			}
			if metricAggKinds[sub.Kind] {
				bucket[sub.Name] = f.metricValue(sub, r.Fields)
			}
		}
		out = append(out, bucket)
		after = key
	}
	resp := map[string]any{"buckets": out}
	if after != nil {
		resp["after_key"] = after
	}
	return resp
}

func stringsSplit(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			out = append(out, trimSpace(cur))
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, trimSpace(cur))
	}
	return out
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && s[start] == ' ' {
		start++
	}
	for end > start && s[end-1] == ' ' {
		end--
	}
	return s[start:end]
}

// compositeSourceName returns the i-th composite source's name (from Raw), or a
// positional fallback.
func compositeSourceName(spec AggSpecInfo, i int) string {
	sources, _ := spec.Raw["sources"].([]any)
	if i >= len(sources) {
		return fmt.Sprintf("s%d", i)
	}
	sm, _ := sources[i].(map[string]any)
	for name := range sm {
		return name
	}
	return fmt.Sprintf("s%d", i)
}

// formatMultiTerms renders multi_terms: buckets whose key is the array of the
// grouped field values, plus key_as_string.
func (f *aggFormatter) formatMultiTerms(results map[string][]AggRow, spec AggSpecInfo, path []string, disc string, filter map[string]string) map[string]any {
	parts := append(append([]string{}, path...), spec.GroupPart)
	rows := f.matchingRows(results[discKey(parts, disc)], filter)
	fields := stringsSplit(spec.GroupPart)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if f.stopped() {
			return nil
		}
		key := make([]any, 0, len(fields))
		keyStr := ""
		for i, f := range fields {
			val := r.Fields[spec.backendGroupField(f)]
			key = append(key, val)
			if i > 0 {
				keyStr += ","
			}
			keyStr += fmt.Sprint(val)
		}
		bucket := map[string]any{"key": key, "key_as_string": keyStr, "doc_count": r.Count}
		for _, sub := range spec.SubAggs {
			if f.stopped() {
				return nil
			}
			if isPipelineAggKind(sub.Kind) {
				continue
			}
			if metricAggKinds[sub.Kind] {
				bucket[sub.Name] = f.metricValue(sub, r.Fields)
			}
		}
		out = append(out, bucket)
	}
	return map[string]any{"buckets": out}
}

func (s AggSpecInfo) backendGroupField(field string) string {
	if source := s.GroupFields[field]; source != "" {
		return source
	}
	return field
}
