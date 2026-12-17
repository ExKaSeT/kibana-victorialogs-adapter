package response

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

const (
	aggsScannerInitBuf = 64 * 1024
	aggsScannerMaxBuf  = 10 * 1024 * 1024
	countField         = "count"
	vlTimeBucketField  = "_time"
	aggKindDateHist    = "date_histogram"
	aggKindHistogram   = "histogram"
	aggKindTerms       = "terms"
	aggKindPercentiles = "percentiles"
	aggKindCardinality = "cardinality"
	aggKindValueCount  = "value_count"
	aggKindStats       = "stats"
	aggKindExtended    = "extended_stats"
)

// ESAggregations is the top-level "aggregations" field in an _search response.
// Values are either bucket sets (ESAggBuckets) or metric objects.
type ESAggregations map[string]any

type ESAggBuckets struct {
	Buckets                 []ESAggBucket `json:"buckets"`
	DocCountErrorUpperBound *int64        `json:"doc_count_error_upper_bound,omitempty"`
	SumOtherDocCount        *int64        `json:"sum_other_doc_count,omitempty"`
}

type ESAggBucket struct {
	Key         any            `json:"key"`
	KeyAsString string         `json:"key_as_string,omitempty"`
	DocCount    int64          `json:"doc_count"`
	Aggs        ESAggregations `json:"-"`
}

func (b ESAggBucket) MarshalJSON() ([]byte, error) {
	out := map[string]any{
		"key":       b.Key,
		"doc_count": b.DocCount,
	}
	if b.KeyAsString != "" {
		out["key_as_string"] = b.KeyAsString
	}
	for name, agg := range b.Aggs {
		out[name] = agg
	}
	return json.Marshal(out)
}

// AggSpecInfo is the agg-tree info the response formatter needs; it mirrors
// query.AggSpec after plan annotation (aliases + group tokens).
type AggSpecInfo struct {
	DateHistogram     *query.DateHistogram
	Name, Kind, Field string
	FieldType         string
	Alias             string
	GroupPart         string
	SampleGroupPart   string
	Size              int
	Percents          []float64
	// Conds/CondLabels are the per-bucket LogsQL filter and display key for a
	// conditional bucket, in bucket order.
	Conds          []string
	CondLabels     []string
	CompositeTypes map[string]string
	GroupFields    map[string]string
	Raw            map[string]any
	SubAggs        []AggSpecInfo
}

// AggRow is one VL stats result row.
type AggRow struct {
	Fields map[string]any
	Count  int64
}

var metricAggKinds = map[string]bool{
	"avg": true, "sum": true, "min": true, "max": true,
	aggKindCardinality: true, aggKindValueCount: true, aggKindPercentiles: true,
	aggKindStats: true, aggKindExtended: true,
}

// ParseAggRows reads VL stats NDJSON into rows (counts arrive as strings).
func ParseAggRows(r io.Reader) ([]AggRow, error) {
	return parseAggRows(r, false)
}

// ParseNativeHistogramRows validates the mandatory columns of native _time buckets.
func ParseNativeHistogramRows(r io.Reader) ([]AggRow, error) {
	return parseAggRows(r, true)
}

func parseAggRows(r io.Reader, nativeHistogram bool) ([]AggRow, error) {
	rows := []AggRow{}
	var total int64
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, aggsScannerInitBuf), aggsScannerMaxBuf)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(line, &fields); err != nil {
			return nil, err
		}
		var count int64
		if nativeHistogram {
			var err error
			count, err = nativeHistogramCount(line, fields)
			if err != nil {
				return nil, err
			}
			if count > math.MaxInt64-total {
				return nil, fmt.Errorf("native histogram count overflow")
			}
			total += count
		} else {
			count = int64(toInt(fields[countField]))
		}
		rows = append(rows, AggRow{Fields: fields, Count: count})
	}
	return rows, scanner.Err()
}

// FormatAggsMulti assembles the ES aggregations object from per-bucket-path
// stats results. Each bucket node reads rows from the query keyed by its own
// group-by parts, filtered down by its ancestors' bucket keys.
func FormatAggsMulti(ctx context.Context, results map[string][]AggRow, specs []AggSpecInfo) (ESAggregations, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f := aggFormatter{ctx: ctx}
	out := ESAggregations{}
	for _, spec := range specs {
		out[spec.Name] = f.formatAggNode(results, spec, nil, "", nil)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	formatErr := f.dateHistogramError(out)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if formatErr != nil {
		return nil, formatErr
	}
	f.applyPipelineAggs(out, specs)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// aggFormatter shares one cancellation checkpoint across grouping, expansion
// and pipeline work. Poll the context in batches to keep hot loops inexpensive.
type aggFormatter struct {
	ctx   context.Context
	steps uint
	err   error
}

const aggContextBatch = 256

func (f *aggFormatter) stopped() bool {
	f.steps++
	if f.err == nil && f.steps%aggContextBatch == 0 {
		f.err = f.ctx.Err()
	}
	return f.err != nil
}

func (f *aggFormatter) stoppedNow() bool {
	f.err = f.ctx.Err()
	return f.err != nil
}

// discKey mirrors query.AggQuery.Key: group-by parts joined by ",", plus a
// "|discriminator" when a cond chain applies. The formatter and planner must
// agree on this key to share the per-bucket VL result sets.
func discKey(parts []string, disc string) string {
	k := strings.Join(parts, ",")
	if disc != "" {
		return k + "|" + disc
	}
	return k
}

func (f *aggFormatter) formatAggNode(results map[string][]AggRow, spec AggSpecInfo, path []string, disc string, filter map[string]string) any {
	if f.stopped() {
		return nil
	}
	if metricAggKinds[spec.Kind] {
		row := f.firstMatchingRow(results[discKey(path, disc)], filter)
		return f.metricValue(spec, row)
	}
	if supportedPipelineKinds[spec.Kind] {
		// Pipeline aggs are computed in a post-pass over built buckets.
		return nil
	}
	if isCondAggKind(spec.Kind) {
		return f.formatCondBuckets(results, spec, path, filter)
	}
	switch spec.Kind {
	case "sampler":
		return f.formatSamplerBucket(results, spec)
	case "global":
		return f.formatGlobalBucket(results, spec, path)
	case "composite":
		return f.formatComposite(results, spec, path, disc, filter)
	case "multi_terms":
		return f.formatMultiTerms(results, spec, path, disc, filter)
	}
	parts := append(append([]string{}, path...), spec.GroupPart)
	rows := f.matchingRows(results[discKey(parts, disc)], filter)
	if f.stopped() {
		return nil
	}
	if spec.DateHistogram != nil {
		return f.formatDateHistogram(results, spec, parts, disc, filter, rows)
	}
	return f.bucketize(results, spec, parts, disc, filter, rows)
}

func (f *aggFormatter) formatSamplerBucket(results map[string][]AggRow, spec AggSpecInfo) map[string]any {
	if spec.SampleGroupPart != "" {
		return f.formatSharedSampler(results, spec)
	}
	var count int64
	rows := results[discKey(nil, spec.GroupPart)]
	if len(rows) > 0 {
		count = rows[0].Count
	}
	out := map[string]any{"doc_count": count}
	for _, child := range spec.SubAggs {
		if f.stopped() {
			return nil
		}
		out[child.Name] = f.formatAggNode(results, child, nil, spec.GroupPart, nil)
	}
	return out
}

func (f *aggFormatter) formatSharedSampler(results map[string][]AggRow, spec AggSpecInfo) map[string]any {
	rows := results[discKey([]string{spec.SampleGroupPart}, spec.GroupPart)]
	var docCount int64
	for _, row := range rows {
		if f.stopped() {
			return nil
		}
		docCount += row.Count
	}
	out := map[string]any{"doc_count": docCount}
	for _, child := range spec.SubAggs {
		if f.stopped() {
			return nil
		}
		if child.Kind == aggKindValueCount {
			valueCount := 0
			for _, row := range rows {
				if f.stopped() {
					return nil
				}
				valueCount += toInt(row.Fields[child.Alias])
			}
			out[child.Name] = map[string]any{"value": valueCount}
			continue
		}
		out[child.Name] = f.formatAggNode(results, child, nil, spec.GroupPart, nil)
	}
	return out
}

var condAggKinds = map[string]bool{
	"filter": true, "filters": true, "range": true, "date_range": true,
	"adjacency_matrix": true, "missing": true, "ip_range": true, "rare_terms": true,
}

func isCondAggKind(kind string) bool { return condAggKinds[kind] }

// supportedPipelineKinds mirrors query.supportedPipelineKinds (formatter copy).
var supportedPipelineKinds = map[string]bool{
	"derivative": true, "cumulative_sum": true, "moving_avg": true,
	"serial_diff": true, "bucket_sort": true, "avg_bucket": true,
	"sum_bucket": true, "min_bucket": true, "max_bucket": true,
	"stats_bucket": true, "extended_stats_bucket": true, "percentiles_bucket": true,
}

func isPipelineAggKind(kind string) bool {
	return supportedPipelineKinds[kind]
}

type aggBucketGroup struct {
	raw         string
	key         any
	keyAsString string
	millis      int64
	num         float64
	count       int64
	first       map[string]any
	numberKey   *big.Rat
}

func (f *aggFormatter) bucketize(results map[string][]AggRow, spec AggSpecInfo, parts []string, disc string, filter map[string]string, rows []AggRow) ESAggBuckets {
	keyField := bucketKeyField(spec)
	groups := map[string]*aggBucketGroup{}
	order := []string{}
	for _, row := range rows {
		if f.stopped() {
			return ESAggBuckets{}
		}
		value := row.Fields[keyField]
		if spec.Kind == aggKindTerms && spec.Raw["missing"] == nil && (value == nil || value == "") {
			continue
		}
		raw := fmt.Sprint(value)
		g := groups[raw]
		if g == nil {
			g = newBucketGroup(spec, raw, value)
			g.first = row.Fields
			groups[raw] = g
			order = append(order, raw)
		}
		g.count += row.Count
	}
	if f.stoppedNow() {
		return ESAggBuckets{}
	}
	out := ESAggBuckets{}
	if spec.Kind == aggKindTerms {
		order = f.selectTerms(results, spec, groups, order, &out)
	} else {
		sortBucketGroups(spec, groups, order)
	}
	if f.stoppedNow() {
		return ESAggBuckets{}
	}
	out.Buckets = make([]ESAggBucket, 0, len(order))
	for _, raw := range order {
		if f.stopped() {
			return ESAggBuckets{}
		}
		g := groups[raw]
		bucket := ESAggBucket{Key: g.key, KeyAsString: g.keyAsString, DocCount: g.count}
		if len(spec.SubAggs) > 0 {
			bucket.Aggs = f.childAggs(results, spec, parts, disc, filter, keyField, g)
		}
		out.Buckets = append(out.Buckets, bucket)
	}
	return out
}

func (f *aggFormatter) childAggs(results map[string][]AggRow, spec AggSpecInfo, parts []string, disc string, filter map[string]string, keyField string, g *aggBucketGroup) ESAggregations {
	childFilter := make(map[string]string, len(filter)+1)
	for k, v := range filter {
		childFilter[k] = v
	}
	childFilter[keyField] = g.raw

	aggs := ESAggregations{}
	for _, sub := range spec.SubAggs {
		if f.stopped() {
			return nil
		}
		if isPipelineAggKind(sub.Kind) {
			continue // filled in by the pipeline post-pass
		}
		if sub.Kind == "top_hits" {
			continue // filled by the proxy post-pass (per-bucket doc fetch)
		}
		if metricAggKinds[sub.Kind] {
			// Metric children were computed as extra columns of this node's query.
			aggs[sub.Name] = f.metricValue(sub, g.first)
			continue
		}
		aggs[sub.Name] = f.formatAggNode(results, sub, parts, disc, childFilter)
	}
	return aggs
}

func newBucketGroup(spec AggSpecInfo, raw string, val any) *aggBucketGroup {
	g := &aggBucketGroup{raw: raw, key: val}
	switch spec.Kind {
	case aggKindTerms:
		g.key, g.numberKey = termKey(raw, val, spec.FieldType)
	case aggKindDateHist:
		g.key, g.keyAsString, g.millis = timeBucketKey(val)
	case aggKindHistogram:
		g.num, _ = strconv.ParseFloat(raw, 64)
		g.key = g.num
	}
	return g
}

func sortBucketGroups(spec AggSpecInfo, groups map[string]*aggBucketGroup, order []string) {
	sort.SliceStable(order, func(i, j int) bool {
		left, right := groups[order[i]], groups[order[j]]
		switch spec.Kind {
		case aggKindDateHist:
			return left.millis < right.millis
		case aggKindHistogram:
			return left.num < right.num
		default:
			if left.count != right.count {
				return left.count > right.count
			}
			return left.raw < right.raw
		}
	})
}

func bucketKeyField(spec AggSpecInfo) string {
	if spec.Kind == aggKindDateHist {
		return vlTimeBucketField
	}
	return spec.Field
}

func (f *aggFormatter) matchingRows(rows []AggRow, filter map[string]string) []AggRow {
	if len(filter) == 0 {
		return rows
	}
	out := make([]AggRow, 0, len(rows))
	for _, row := range rows {
		if f.stopped() {
			return nil
		}
		if rowMatches(row, filter) {
			out = append(out, row)
		}
	}
	return out
}

func (f *aggFormatter) firstMatchingRow(rows []AggRow, filter map[string]string) map[string]any {
	for _, row := range rows {
		if f.stopped() {
			return nil
		}
		if rowMatches(row, filter) {
			return row.Fields
		}
	}
	return nil
}

func rowMatches(row AggRow, filter map[string]string) bool {
	for field, want := range filter {
		if fmt.Sprint(row.Fields[field]) != want {
			return false
		}
	}
	return true
}

func (f *aggFormatter) metricValue(spec AggSpecInfo, row map[string]any) any {
	switch spec.Kind {
	case aggKindPercentiles:
		values := make(map[string]any, len(spec.Percents))
		for i, p := range spec.Percents {
			if f.stopped() {
				return nil
			}
			values[percentKey(p)] = floatOrNil(row, fmt.Sprintf("%s_p%d", spec.Alias, i))
		}
		return map[string]any{"values": values}
	case aggKindCardinality, aggKindValueCount:
		n := 0
		if row != nil {
			n = toInt(row[spec.Alias])
		}
		return map[string]any{"value": n}
	case aggKindStats, aggKindExtended:
		return statsValue(spec, row)
	default:
		return map[string]any{"value": floatOrNil(row, spec.Alias)}
	}
}

// statsValue assembles the ES stats/extended_stats object. count/min/max/sum/avg
// come straight from VL columns; variance and std_deviation are derived (VL
// exposes only stddev natively).
func statsValue(spec AggSpecInfo, row map[string]any) map[string]any {
	count := 0
	if row != nil {
		count = toInt(row[spec.Alias+"_c"])
	}
	avg := toFloat(floatOrNil(row, spec.Alias+"_avg"))
	stddev := toFloat(floatOrNil(row, spec.Alias+"_stddev"))
	out := map[string]any{
		"count": count,
		"min":   floatOrNil(row, spec.Alias+"_min"),
		"max":   floatOrNil(row, spec.Alias+"_max"),
		"avg":   floatOrNil(row, spec.Alias+"_avg"),
		"sum":   floatOrNil(row, spec.Alias+"_sum"),
	}
	if spec.Kind != aggKindExtended {
		return out
	}
	variance := stddev * stddev
	out["sum_of_squares"] = variance*float64(count) + avg*avg*float64(count)
	out["variance"] = finiteOrNil(variance)
	out["std_deviation"] = finiteOrNil(stddev)
	return out
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

// floatOrNil extracts a finite metric value or nil. VL emits "NaN"/"Inf"
// strings when a stats function has no numeric input; ES reports null there,
// and encoding/json rejects non-finite floats outright.
func floatOrNil(row map[string]any, col string) any {
	if row == nil {
		return nil
	}
	switch v := row[col].(type) {
	case float64:
		return finiteOrNil(v)
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return finiteOrNil(f)
		}
	}
	return nil
}

func finiteOrNil(f float64) any {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return f
}

// percentKey renders an ES percentiles key ("50.0", "99.9").
func percentKey(p float64) string {
	s := strconv.FormatFloat(p, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// timeBucketKey converts a VL _time bucket to an ES date_histogram key
// (key = epoch millis, key_as_string = ISO-8601).
func timeBucketKey(tval any) (any, string, int64) {
	if s, ok := tval.(string); ok {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			ms := t.UnixMilli()
			return ms, t.UTC().Format("2006-01-02T15:04:05.000Z"), ms
		}
		return s, "", 0
	}
	return tval, "", 0
}

func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// ParseTotalCount reads the single-row result of a VL `| stats count() as count`
// pipeline. Even no matches must produce an explicit zero. Read through EOF
// so a truncated transport response cannot be mistaken for an exact total.
func ParseTotalCount(r io.Reader) (int, error) {
	scanner := bufio.NewScanner(r)
	var row struct {
		Count json.Number `json:"count"`
	}
	if scanner.Scan() {
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			return 0, fmt.Errorf("decode total count: %w", err)
		}
		if scanner.Scan() {
			return 0, fmt.Errorf("multiple total count rows")
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(row.Count.String())
	if err != nil || count < 0 {
		return 0, fmt.Errorf("missing or invalid total count")
	}
	return count, nil
}
