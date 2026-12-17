package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTermsSize         = 10
	defaultHistogramInterval = "1m"

	aggKindTerms         = "terms"
	aggKindDateHistogram = "date_histogram"
	aggKindHistogram     = "histogram"
	aggKindPercentiles   = "percentiles"
	aggKindCardinality   = "cardinality"
	aggKindValueCount    = "value_count"
	aggKindStats         = "stats"
	aggKindExtendedStats = "extended_stats"
)

// intervalKeys is the priority-ordered list of fields ES uses for histogram intervals.
var intervalKeys = []string{"fixed_interval", "calendar_interval", "interval"}

// defaultPercents mirrors ES's percentiles defaults.
var defaultPercents = []float64{1, 5, 25, 50, 75, 95, 99}

var metricKinds = map[string]bool{
	"avg": true, "sum": true, "min": true, "max": true,
	aggKindCardinality: true, aggKindValueCount: true, aggKindPercentiles: true,
	aggKindStats: true, aggKindExtendedStats: true,
}

// AggPlanOpts carries context the planner needs beyond the base query: the
// Translator for nested filter clauses (conditional buckets) and the request
// time window (date_range bounds, auto_date_histogram interval selection).
type AggPlanOpts struct {
	Tr             *Translator
	Start, End     time.Time
	FieldTypes     map[string]string
	KeywordAliases map[string]string
}

// AggSpec is a parsed aggregation request.
type AggSpec struct {
	Name        string
	Kind        string
	Field       string
	SourceField string
	Interval    string    // date_histogram/histogram bucket step
	Size        int       // terms (default 10)
	Percents    []float64 // percentiles only
	// Alias and GroupPart are assigned by BuildAggPlan: the VL result-column
	// prefix for metric kinds, and the logical bucket-path token for bucket kinds.
	Alias           string
	GroupPart       string
	SampleGroupPart string // terms group carrying both sampler counts
	SubAggs         []AggSpec
	DateHistogram   *DateHistogram
	// Raw is the kind's raw params (filter clauses, ranges, composite sources),
	// captured at parse time for the planner and formatter.
	Raw map[string]any
	// Conds/CondLabels are assigned by BuildAggPlan for conditional buckets:
	// the per-bucket LogsQL filter and its display key, in bucket order.
	Conds          []string
	CondLabels     []string
	CompositeTypes map[string]string
	GroupFields    map[string]string
}

// BackendField is the VictoriaLogs column for the requested field.
func (s AggSpec) BackendField() string {
	if s.SourceField != "" {
		return s.SourceField
	}
	return s.Field
}

// AggQuery is one VL stats pipeline of an aggregation plan, keyed by its
// group-by parts (and a discriminator for conditional buckets). The response
// formatter looks results up by the same key.
type AggQuery struct {
	Parts      []string
	Disc       string
	LogsQL     string
	IgnoreTime bool
}

func (q AggQuery) Key() string {
	key := strings.Join(q.Parts, ",")
	if q.Disc != "" {
		return key + "|" + q.Disc
	}
	return key
}

// ParseAggs reads the top-level "aggs"/"aggregations" object and returns specs
// in name order (deterministic queries and aliases).
func ParseAggs(body []byte) ([]AggSpec, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	return parseSubAggs(raw)
}

func parseAggDefs(raw json.RawMessage) ([]AggSpec, error) {
	var defs map[string]json.RawMessage
	if err := json.Unmarshal(raw, &defs); err != nil {
		return nil, err
	}
	if defs == nil {
		return nil, fmt.Errorf("aggregation definitions must be an object")
	}
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]AggSpec, 0, len(defs))
	for _, name := range names {
		spec, err := parseAggNode(name, defs[name])
		if err != nil {
			return nil, err
		}
		out = append(out, spec)
	}
	return out, nil
}

func parseAggNode(name string, raw json.RawMessage) (AggSpec, error) {
	var node map[string]json.RawMessage
	if err := json.Unmarshal(raw, &node); err != nil {
		return AggSpec{}, err
	}
	subAggs, err := parseSubAggs(node)
	if err != nil {
		return AggSpec{}, err
	}
	if rawMeta, ok := node["meta"]; ok {
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(rawMeta, &meta); err != nil || meta == nil {
			return AggSpec{}, fmt.Errorf("aggregation metadata must be an object")
		}
	}
	var kind string
	for key := range node {
		if isAggMetaKey(key) {
			continue
		}
		if kind != "" || key == "" {
			return AggSpec{}, fmt.Errorf("aggregation must have exactly one type")
		}
		kind = key
	}
	if kind == "" {
		return AggSpec{}, fmt.Errorf("aggregation must have exactly one type")
	}
	var params map[string]any
	if err := json.Unmarshal(node[kind], &params); err != nil || params == nil {
		return AggSpec{}, fmt.Errorf("aggregation parameters must be an object")
	}
	if kind == "composite" && params["after"] != nil {
		if err := preserveCompositeCursor(node[kind], params); err != nil {
			return AggSpec{}, err
		}
	}
	spec := parseAggSpec(name, kind, params)
	spec.SubAggs = subAggs
	return spec, nil
}

func preserveCompositeCursor(raw json.RawMessage, params map[string]any) error {
	var cursor struct {
		After json.RawMessage `json:"after"`
	}
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(cursor.After))
	decoder.UseNumber()
	var after map[string]any
	if err := decoder.Decode(&after); err != nil {
		return fmt.Errorf("parse composite after: %w", err)
	}
	params["after"] = after
	return nil
}

func parseSubAggs(node map[string]json.RawMessage) ([]AggSpec, error) {
	raw, ok := node["aggs"]
	if _, also := node["aggregations"]; ok && also {
		return nil, fmt.Errorf("use one aggregation definitions object")
	}
	if !ok {
		raw, ok = node["aggregations"]
	}
	if !ok {
		return nil, nil
	}
	return parseAggDefs(raw)
}

func isAggMetaKey(key string) bool {
	return key == "aggs" || key == "aggregations" || key == "meta"
}

func parseAggSpec(name, kind string, params map[string]any) AggSpec {
	spec := AggSpec{Name: name, Kind: kind, Size: defaultTermsSize, Raw: params}
	if f, ok := params["field"].(string); ok {
		spec.Field = f
	}
	for _, key := range intervalKeys {
		switch v := params[key].(type) {
		case string:
			spec.Interval = v
		case float64:
			spec.Interval = trimFloat(v)
		}
		if spec.Interval != "" {
			break
		}
	}
	if s, ok := params["size"].(float64); ok {
		spec.Size = int(s)
	}
	if b, ok := params["buckets"].(float64); ok {
		// auto_date_histogram targets a bucket count rather than a size.
		spec.Size = int(b)
	}
	if raw, ok := params["percents"].([]any); ok {
		for _, v := range raw {
			if f, ok := v.(float64); ok {
				spec.Percents = append(spec.Percents, f)
			}
		}
	}
	if kind == aggKindPercentiles && len(spec.Percents) == 0 {
		spec.Percents = defaultPercents
	}
	return spec
}

// BuildAggPlan turns parsed specs into VL stats queries: one per bucket node
// (grouped by the bucket path down to that node, carrying its metric children
// as extra columns), merged when paths coincide. It returns the queries plus
// the specs annotated with the aliases/group tokens the formatter needs.
func BuildAggPlan(base string, opts AggPlanOpts, specs []AggSpec) ([]AggQuery, []AggSpec, error) {
	p := &aggPlanner{base: base, opts: opts, drafts: map[string]*aggDraft{}, groupColumns: map[string][]string{}}
	out := make([]AggSpec, len(specs))
	for i := range specs {
		walk := p.walk
		if specs[i].Kind == "sampler" {
			walk = p.walkSampler
		}
		s, err := walk(specs[i], nil)
		if err != nil {
			return nil, nil, err
		}
		out[i] = s
	}
	queries := make([]AggQuery, 0, len(p.order))
	for _, key := range p.order {
		queries = append(queries, p.drafts[key].build(base, p.groupColumns))
	}
	return queries, out, nil
}

type aggPlanner struct {
	base         string
	opts         AggPlanOpts
	condChain    []string
	sampleKey    string
	globalScope  string
	sampleSize   int
	drafts       map[string]*aggDraft
	groupColumns map[string][]string
	order        []string
	metricN      int
}

type aggDraft struct {
	parts       []string
	disc        string
	metrics     []string
	sortLimit   int
	sortBy      string // group fields to sort by (composite); empty → count
	sortDir     string // "asc", "desc", or "" (VL default)
	ignoreBase  bool   // global agg: aggregate over all docs, ignoring the query
	ignoreTime  bool
	extraFilter string
	sampleSize  int
}

func (p *aggPlanner) walk(s AggSpec, path []string) (AggSpec, error) {
	s.SourceField = p.opts.KeywordAliases[s.Field]
	if metricKinds[s.Kind] {
		p.annotateMetric(&s, path)
		return s, nil
	}
	if unsupportedPipelineKinds[s.Kind] {
		return s, &UnsupportedFeatureError{Kind: KindPipelineAgg, Feature: s.Kind, Reason: pipelineUnsupportedReason(s.Kind)}
	}
	// Supported pipeline aggs are computed by the formatter post-hoc; the planner
	// carries them through untouched (no draft of their own).
	if supportedPipelineKinds[s.Kind] {
		return s, nil
	}
	if s.Kind == "top_hits" {
		// Doc-fetch "metric": carried through untouched; the proxy fetches the
		// top-N docs per bucket after the stats plan runs (no stats draft).
		return s, nil
	}
	if isCondBucket(s.Kind) {
		return p.walkCond(s, path)
	}
	if isMultiBucket(s.Kind) {
		return p.walkMulti(s, path)
	}
	var token string
	var err error
	if s.Kind == aggKindDateHistogram {
		token, err = p.dateHistogramGroup(&s)
	} else {
		token, err = p.groupToken(s)
	}
	if err != nil {
		return s, err
	}
	s.GroupPart = token
	nodePath := append(append([]string{}, path...), token)
	d := p.draft(nodePath)
	d.extraFilter = joinAggFilters(p.condChain...)
	if s.Kind == aggKindTerms && termsIncludeZeroCounts(s) {
		p.planTermsUniverse(token)
	}
	for i := range s.SubAggs {
		sub, err := p.walk(s.SubAggs[i], nodePath)
		if err != nil {
			return s, err
		}
		s.SubAggs[i] = sub
	}
	return s, nil
}

// annotateMetric attaches a metric's columns to the draft at the current path
// (discriminated by the cond chain, so a metric under a conditional bucket lands
// in that bucket's own query — once per bucket as walkCond recurses).
func (p *aggPlanner) annotateMetric(s *AggSpec, path []string) {
	s.Alias = fmt.Sprintf("__m%d", p.metricN)
	p.metricN++
	d := p.draft(path)
	d.metrics = append(d.metrics, metricColumns(*s)...)
}

// draft returns the planned query for a group-by path under the current cond
// chain, creating it if absent. The discriminator is the joined cond chain, so
// every descendant of a conditional bucket keeps its own result set.
func (p *aggPlanner) draft(parts []string) *aggDraft {
	disc := strings.Join(p.condChain, " AND ")
	if p.globalScope != "" {
		disc = joinKey([]string{p.globalScope}, disc)
	}
	if p.sampleKey != "" {
		disc = p.sampleKey
	}
	key := joinKey(parts, disc)
	if d, ok := p.drafts[key]; ok {
		return d
	}
	d := &aggDraft{parts: parts, disc: disc, sampleSize: p.sampleSize, ignoreBase: p.globalScope != ""}
	p.drafts[key] = d
	p.order = append(p.order, key)
	return d
}

func joinKey(parts []string, disc string) string {
	k := strings.Join(parts, ",")
	if disc != "" {
		return k + "|" + disc
	}
	return k
}

func (d *aggDraft) build(base string, columns map[string][]string) AggQuery {
	filter := base
	extra := d.extraFilter
	if d.ignoreBase {
		filter = "*"
	}
	if extra != "" {
		filter = ConjoinFilters(filter, extra)
	}
	var sb strings.Builder
	sb.WriteString(filter)
	if d.sampleSize > 0 {
		fmt.Fprintf(&sb, " | sort by (_time desc, _stream_id, _msg, _id) limit %d", d.sampleSize)
	}
	sb.WriteString(" | stats ")
	if len(d.parts) > 0 {
		fmt.Fprintf(&sb, "by (%s) ", strings.Join(backendGroupColumns(d.parts, columns), ", "))
	}
	sb.WriteString(strings.Join(append([]string{"count() as count"}, d.metrics...), ", "))
	if d.sortLimit > 0 && len(d.metrics) == 0 {
		field := d.sortBy
		if field == "" {
			field = "count"
		}
		if d.sortDir == "" {
			fmt.Fprintf(&sb, " | sort by (%s) limit %d", field, d.sortLimit)
		} else {
			fmt.Fprintf(&sb, " | sort by (%s %s) limit %d", field, d.sortDir, d.sortLimit)
		}
	}
	return AggQuery{Parts: d.parts, Disc: d.disc, LogsQL: sb.String(), IgnoreTime: d.ignoreTime}
}

const termsUniverseDisc = "$terms-zero"

func termsIncludeZeroCounts(spec AggSpec) bool {
	minimum, ok := spec.Raw["min_doc_count"].(float64)
	return ok && minimum == 0
}

func (p *aggPlanner) planTermsUniverse(group string) {
	parts := []string{group}
	key := joinKey(parts, termsUniverseDisc)
	if _, exists := p.drafts[key]; exists {
		return
	}
	p.drafts[key] = &aggDraft{parts: parts, disc: termsUniverseDisc, ignoreBase: true, ignoreTime: true}
	p.order = append(p.order, key)
}

func (p *aggPlanner) groupToken(s AggSpec) (string, error) {
	switch s.Kind {
	case aggKindTerms:
		return p.groupPart(s.Field, FormatField(s.BackendField())), nil
	case aggKindHistogram:
		if s.Interval == "" {
			return "", fmt.Errorf("histogram agg %q requires an interval", s.Name)
		}
		if validateNumber("double", s.Interval) != nil {
			return "", unsafeAggBound(s.Kind)
		}
		return p.groupPart(s.Field+":"+s.Interval, FormatField(s.BackendField())+":"+s.Interval), nil
	default:
		return "", unsupportedAggKind(s.Kind)
	}
}

// metricColumns renders "expr as alias" stats columns for a metric spec.
// Percentiles fan out to one quantile column per percent (alias_p<i>).
func metricColumns(s AggSpec) []string {
	field := FormatField(s.BackendField())
	switch s.Kind {
	case aggKindPercentiles:
		cols := make([]string, 0, len(s.Percents))
		for i, pc := range s.Percents {
			cols = append(cols, fmt.Sprintf("quantile(%s, %s) as %s_p%d", trimFloat(pc/100), field, s.Alias, i))
		}
		return cols
	case aggKindCardinality:
		return []string{fmt.Sprintf("count_uniq(%s) as %s", field, s.Alias)}
	case aggKindValueCount:
		return []string{fmt.Sprintf("count(%s) as %s", field, s.Alias)}
	case aggKindStats:
		return []string{
			fmt.Sprintf("count() as %s_c", s.Alias),
			fmt.Sprintf("min(%s) as %s_min", field, s.Alias),
			fmt.Sprintf("max(%s) as %s_max", field, s.Alias),
			fmt.Sprintf("sum(%s) as %s_sum", field, s.Alias),
			fmt.Sprintf("avg(%s) as %s_avg", field, s.Alias),
		}
	case aggKindExtendedStats:
		// stddev is the only VL-native spread measure; variance and the
		// std_deviation bounds are derived in the formatter from count/avg/stddev.
		return []string{
			fmt.Sprintf("count() as %s_c", s.Alias),
			fmt.Sprintf("min(%s) as %s_min", field, s.Alias),
			fmt.Sprintf("max(%s) as %s_max", field, s.Alias),
			fmt.Sprintf("sum(%s) as %s_sum", field, s.Alias),
			fmt.Sprintf("avg(%s) as %s_avg", field, s.Alias),
			fmt.Sprintf("stddev(%s) as %s_stddev", field, s.Alias),
		}
	default: // avg, sum, min, max map 1:1 onto LogsQL stats functions
		return []string{fmt.Sprintf("%s(%s) as %s", s.Kind, field, s.Alias)}
	}
}

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
