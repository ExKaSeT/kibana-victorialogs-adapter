package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/query"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/response"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/tenant"
)

const (
	// Backend label for metrics.
	backendVL = "vl"

	// Query type labels for translation-duration metrics.
	queryTypeSearch  = "search"
	queryTypeMSearch = "msearch"

	// Translation error categories.
	translationErrParse       = "parse"
	translationErrUnsupported = "unsupported"

	// ES error type for features the backend cannot execute.
	unsupportedFeatureType = "unsupported_feature"

	// Default index name when the path carries none.
	defaultIndex = "logs"

	// defaultSearchSize mirrors Elasticsearch's default "size" (10) when a search
	// request omits it. VL's limit caps the rows fetched so the proxy never pulls
	// the whole matching dataset just to honor a small page.
	defaultSearchSize = 10
)

func (p *Proxy) handleLogQuery(w http.ResponseWriter, r *http.Request) {
	p.incBackendRequests(backendVL)

	// Resolve the VL tenant from the request's index once; every backend
	// call for this request inherits it via context.
	if t, ok := p.tenants.Resolve(extractIndex(r.URL.Path)); ok {
		r = r.WithContext(tenant.NewContext(r.Context(), t))
	}

	// ES|QL (POST /_query, /_query/async): translate the FROM/LIMIT subset (plus
	// the body's Query DSL filter for the time window) to VictoriaLogs. Richer
	// ES|QL is rejected inside handleESQL with a typed unsupported_feature.
	if strings.HasPrefix(r.URL.Path, "/_query") {
		p.handleESQL(w, r)
		return
	}

	// Async-search status/cancel requests carry no body.
	if strings.HasPrefix(r.URL.Path, "/_async_search/") {
		if r.Method == http.MethodDelete {
			writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
			return
		}
		p.writeAsyncEnvelope(w, emptySearchResponse(), http.StatusOK)
		return
	}

	if r.Body == nil {
		writeJSONError(w, http.StatusBadRequest, "missing request body")
		return
	}

	body, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		p.incBackendErrors(backendVL)
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	if len(body) == 0 {
		writeJSONError(w, http.StatusBadRequest, "empty request body")
		return
	}

	if isScrollContinue(r.URL.Path) {
		p.handleScrollContinue(w, r, body)
		return
	}
	if isMSearch(r.URL.Path) {
		p.handleMSearch(w, r, body)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/_async_search") {
		p.handleAsyncSearch(w, r, body)
		return
	}

	p.handleSearch(w, r, body)
}

// searchOutcome carries the result of executing a translated search; status is
// http.StatusOK on success, otherwise msg holds the error and typ its ES type.
// tr is the @timestamp window the search ran in, carried forward so a follow-up
// scroll continuation can re-apply the same time range.
type searchOutcome struct {
	resp   *response.ESSearchResponse
	logsql string
	tr     query.TimeRange
	status int
	msg    string
	typ    string
}

// classifyTranslationErr maps a translation/agg-plan error to its metric
// category (parse | unsupported) and ES error type. UnsupportedFeatureError is
// the only typed case; everything else is a generic status_exception.
func classifyTranslationErr(err error) (category, typ string) {
	var ufe *query.UnsupportedFeatureError
	if errors.As(err, &ufe) {
		return translationErrUnsupported, unsupportedFeatureType
	}
	return translationErrParse, "status_exception"
}

// logUnsupported emits a structured warning for an unsupported feature so
// operators can see exactly what Kibana asked for and was refused. Non-typed
// errors are not logged here.
func (p *Proxy) logUnsupported(r *http.Request, err error) {
	var ufe *query.UnsupportedFeatureError
	if !errors.As(err, &ufe) {
		return
	}
	p.logger.Warn("unsupported feature",
		"kind", ufe.Kind,
		"feature", ufe.Feature,
		"reason", ufe.Reason,
		"request_id", RequestIDFrom(r.Context()),
	)
}

func (p *Proxy) executeSearch(r *http.Request, body []byte) searchOutcome {
	translationStart := time.Now()
	stripped, tr, err := query.ExtractTimeRange(body)
	if err != nil {
		stripped = body
	}
	specs, _ := query.ParseAggs(stripped)

	logsql, err := p.translator.Translate(stripped)
	if err != nil {
		// match_none short-circuits: answer an empty result without calling VL.
		if errors.Is(err, query.ErrMatchNone) {
			return searchOutcome{resp: emptySearchResponse(), status: http.StatusOK}
		}
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}
	p.observeTranslationDuration(queryTypeSearch, time.Since(translationStart))

	// A single top-level top_hits is served by fetching the top N docs directly
	// (VL sort by + limit). Nested/mixed top_hits falls through to BuildAggPlan,
	// which rejects it with a typed unsupported_feature.
	if th := topLevelTopHits(specs); th != nil {
		return p.executeTopHits(r, logsql, tr, th, extractIndex(r.URL.Path))
	}

	// The agg plan is validated before any VL fetch: an unsupported agg fails
	// the whole request — no partial results, no wasted backend roundtrip.
	queries, annotated, err := query.BuildAggPlan(logsql, query.AggPlanOpts{Tr: p.translator, Start: tr.Start, End: tr.End}, specs)
	if err != nil {
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}

	// Hits are capped at the ES "size" so VL only serializes one page; the true
	// matching total is recovered via a separate count query. Aggregations run on
	// the same (filtered) logsql so buckets respect the query.
	resp, err := p.fetchHits(r.Context(), logsql, tr, parseSearchSize(body), extractIndex(r.URL.Path))
	if err != nil {
		p.incBackendErrors(backendVL)
		return searchOutcome{status: http.StatusBadGateway, msg: err.Error()}
	}
	if trackTotalHits(body) {
		resp.Hits.Total = response.ESTotal{Value: p.totalCount(r.Context(), logsql, tr), Relation: "eq"}
	}
	if len(queries) > 0 {
		if err := p.attachAggregations(r, resp, queries, annotated, tr); err != nil {
			return searchOutcome{status: http.StatusBadGateway, msg: err.Error()}
		}
		p.attachNestedTopHits(r, resp.Aggs, annotated, logsql, tr, extractIndex(r.URL.Path))
	}
	return searchOutcome{resp: resp, logsql: logsql, tr: tr, status: http.StatusOK}
}

// fetchHits runs the translated logsql capped at size rows and formats it as an
// ES response. size == 0 (an ES "aggs/count only" request) fetches no hits.
func (p *Proxy) fetchHits(ctx context.Context, logsql string, tr query.TimeRange, size int, index string) (*response.ESSearchResponse, error) {
	if size == 0 {
		return emptySearchResponse(), nil
	}
	vlBody, err := p.vl.Query(ctx, logsql, tr.Start, tr.End, size)
	if err != nil {
		return nil, err
	}
	defer vlBody.Close()
	return response.Format(vlBody, index)
}

// parseSearchSize returns the request's "size", defaulting to ES's 10. A size of
// 0 (ES convention for aggs/count-only) is honored so no hits are fetched.
func parseSearchSize(body []byte) int {
	var v struct {
		Size *int `json:"size"`
	}
	if json.Unmarshal(body, &v) == nil && v.Size != nil && *v.Size >= 0 {
		return *v.Size
	}
	return defaultSearchSize
}

// trackTotalHits reports whether the caller wants an exact hit total. ES tracks
// by default; only an explicit "track_total_hits": false opts out (and skips the
// count query). Numeric caps are treated as "track".
func trackTotalHits(body []byte) bool {
	var v struct {
		Track any `json:"track_total_hits"`
	}
	if json.Unmarshal(body, &v) != nil {
		return true
	}
	if b, ok := v.Track.(bool); ok {
		return b
	}
	return true
}

// totalCount runs a VL `| stats count()` pipeline over the same query window and
// returns the matching-log total, or 0 if the backend can't answer.
func (p *Proxy) totalCount(ctx context.Context, logsql string, tr query.TimeRange) int {
	base := logsql
	if base == "" {
		base = "*"
	}
	body, err := p.vl.Query(ctx, base+" | stats count() as count", tr.Start, tr.End, 0)
	if err != nil {
		p.incBackendErrors(backendVL)
		return 0
	}
	defer body.Close()
	n, err := response.ParseTotalCount(body)
	if err != nil {
		return 0
	}
	return n
}

func (p *Proxy) handleSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	if p.shouldStream(r, body) {
		p.handleStreamSearch(w, r, body)
		return
	}
	out := p.executeSearch(r, body)
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	if scroll := r.URL.Query().Get("scroll"); scroll != "" && p.scrolls != nil {
		size := parseSearchSize(body)
		ctx := p.scrolls.New(out.logsql, out.tr.Start, out.tr.End, size)
		out.resp.ScrollID = ctx.ID
		// Seed the cursor with the maximum _time on the first page so the next
		// continuation resumes just past it instead of re-reading page one.
		if last := maxHitTime(out.resp.Hits.Hits); !last.IsZero() {
			p.scrolls.SetCursor(ctx.ID, last)
		}
	}
	writeJSON(w, http.StatusOK, out.resp)
}

// shouldStream reports whether a search can bypass buffering: streaming is
// enabled, the request is a plain hit fetch (no scroll context to remember,
// no aggregations to attach), and the page is large enough to matter.
func (p *Proxy) shouldStream(r *http.Request, body []byte) bool {
	if p.streamThreshold <= 0 || r.URL.Query().Get("scroll") != "" {
		return false
	}
	if specs, _ := query.ParseAggs(body); len(specs) > 0 {
		return false
	}
	return parseSearchSize(body) >= p.streamThreshold
}

// handleStreamSearch translates and streams hits directly to the wire. The
// total is resolved up front (count pipeline) because it precedes the hit
// array in the response envelope.
func (p *Proxy) handleStreamSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	translationStart := time.Now()
	stripped, tr, err := query.ExtractTimeRange(body)
	if err != nil {
		stripped = body
	}
	logsql, err := p.translator.Translate(stripped)
	if err != nil {
		if errors.Is(err, query.ErrMatchNone) {
			writeJSON(w, http.StatusOK, emptySearchResponse())
			return
		}
		p.writeParseError(w, r, err)
		return
	}
	p.observeTranslationDuration(queryTypeSearch, time.Since(translationStart))

	var total *response.ESTotal
	if trackTotalHits(body) {
		total = &response.ESTotal{Value: p.totalCount(r.Context(), logsql, tr), Relation: "eq"}
	}

	vlBody, err := p.vl.Query(r.Context(), logsql, tr.Start, tr.End, parseSearchSize(body))
	if err != nil {
		p.incBackendErrors(backendVL)
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer vlBody.Close()

	w.Header().Set("Content-Type", "application/json")
	if _, err := response.StreamSearch(w, vlBody, extractIndex(r.URL.Path), total); err != nil {
		// The envelope is already on the wire; all we can do is log.
		p.incBackendErrors(backendVL)
		p.logger.Error("stream search", "error", err)
	}
}

// handleAsyncSearch runs the search synchronously and returns it wrapped in the
// _async_search envelope (already complete), which is how Kibana Discover queries.
func (p *Proxy) handleAsyncSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	out := p.executeSearch(r, body)
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	p.writeAsyncEnvelope(w, out.resp, http.StatusOK)
}

func emptySearchResponse() *response.ESSearchResponse {
	return &response.ESSearchResponse{
		Shards: response.ESShard{Total: 1, Successful: 1},
		Hits: response.ESHits{
			Total: response.ESTotal{Value: 0, Relation: "eq"},
			Hits:  []response.ESHit{},
		},
	}
}

func (p *Proxy) writeAsyncEnvelope(w http.ResponseWriter, resp *response.ESSearchResponse, completion int) {
	now := time.Now().UnixMilli()
	writeJSON(w, http.StatusOK, map[string]any{
		"is_partial":                false,
		"is_running":                false,
		"start_time_in_millis":      now,
		"expiration_time_in_millis": now + 60000,
		"completion_status":         completion,
		"response":                  resp,
	})
}

func (p *Proxy) writeParseError(w http.ResponseWriter, r *http.Request, err error) {
	cat, typ := classifyTranslationErr(err)
	p.incTranslationErrors(cat)
	p.logUnsupported(r, err)
	writeTypedJSONError(w, http.StatusBadRequest, typ, err.Error())
}

// attachAggregations executes a validated aggregation plan (one VL stats query
// per bucket node) and merges the results into the ES response.
func (p *Proxy) attachAggregations(r *http.Request, resp *response.ESSearchResponse, queries []query.AggQuery, annotated []query.AggSpec, tr query.TimeRange) error {
	results := make(map[string][]response.AggRow, len(queries))
	for _, q := range queries {
		rows, ok := p.fetchAggRows(r, q.LogsQL, tr)
		if !ok {
			return fmt.Errorf("aggregation backend query failed")
		}
		results[q.Key()] = rows
	}
	aggs, err := response.FormatAggsMulti(results, toAggInfo(annotated))
	if err != nil {
		return fmt.Errorf("format aggregations: %w", err)
	}
	resp.Aggs = aggs
	return nil
}

func (p *Proxy) fetchAggRows(r *http.Request, logsql string, tr query.TimeRange) ([]response.AggRow, bool) {
	body, err := p.vl.Query(r.Context(), logsql, tr.Start, tr.End, 0)
	if err != nil {
		p.incBackendErrors(backendVL)
		return nil, false
	}
	defer body.Close()
	rows, err := response.ParseAggRows(body)
	if err != nil {
		return nil, false
	}
	return rows, true
}

func toAggInfo(specs []query.AggSpec) []response.AggSpecInfo {
	out := make([]response.AggSpecInfo, 0, len(specs))
	for _, s := range specs {
		out = append(out, response.AggSpecInfo{
			Name: s.Name, Kind: s.Kind, Field: s.Field,
			Alias: s.Alias, GroupPart: s.GroupPart,
			Size: s.Size, Percents: s.Percents,
			Conds: s.Conds, CondLabels: s.CondLabels,
			Raw:     s.Raw,
			SubAggs: toAggInfo(s.SubAggs),
		})
	}
	return out
}

func extractIndex(path string) string {
	trimmed := strings.TrimPrefix(path, "/")
	slash := strings.Index(trimmed, "/")
	if slash <= 0 {
		return defaultIndex
	}
	return trimmed[:slash]
}

func (p *Proxy) handleMSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	lines, err := parseNDJSON(body)
	if err != nil {
		p.writeParseError(w, r, err)
		return
	}

	if p.metrics != nil {
		start := time.Now()
		p.metrics.TranslationDuration.WithLabelValues(queryTypeMSearch).Observe(time.Since(start).Seconds())
	}

	// Each msearch pair is: header line + body line.
	responses := make([]any, 0, len(lines)/2)
	for i := 0; i+1 < len(lines); i += 2 {
		responses = append(responses, p.translateMSearchPair(r, lines[i+1]))
	}

	// ES's _msearch contract is a single JSON document {"responses":[...]} with
	// one entry per header/body pair — never newline-delimited. Kibana and the ES
	// clients parse the whole body as one object and read .responses[]; emitting
	// NDJSON here breaks every multi-search consumer on log indices.
	writeJSON(w, http.StatusOK, map[string]any{"responses": responses})
}

// translateMSearchPair runs one _msearch pair through the same execution path
// as a standalone _search (so it gains agg attachment and typed errors); the
// result is an ES response on success or an msearchError entry on failure.
func (p *Proxy) translateMSearchPair(r *http.Request, queryBody json.RawMessage) any {
	out := p.executeSearch(r, []byte(queryBody))
	if out.status != http.StatusOK {
		return msearchError(out.status, out.typ, out.msg)
	}
	return out.resp
}

func (p *Proxy) handleScrollContinue(w http.ResponseWriter, r *http.Request, body []byte) {
	p.incBackendRequests(backendVL)
	var req struct {
		ScrollID string `json:"scroll_id"`
	}
	// ES clients may pass scroll_id in the JSON body or the query string; the
	// body was already drained upstream by handleLogQuery, so decode the slice.
	_ = json.Unmarshal(body, &req)
	if req.ScrollID == "" {
		req.ScrollID = r.URL.Query().Get("scroll_id")
	}
	if p.scrolls == nil || req.ScrollID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing scroll_id")
		return
	}
	ctx := p.scrolls.Get(req.ScrollID)
	if ctx == nil {
		writeJSONError(w, http.StatusNotFound, "scroll context expired or not found")
		return
	}

	// Continue from where the previous page left off. VictoriaLogs has no row
	// cursor: with "limit" it returns the rows with the smallest _time inside
	// the window. We therefore narrow the window's start to just past the last
	// returned _time (the cursor) and re-apply the original end + page size, so
	// each continuation advances past the previous page instead of re-reading
	// the whole result set with an unbounded limit.
	start := ctx.Start
	if !ctx.Cursor.IsZero() {
		start = ctx.Cursor.Add(time.Nanosecond)
	}
	size := ctx.Size
	if size <= 0 {
		size = defaultSearchSize
	}

	vlBody, err := p.vl.Query(r.Context(), ctx.LogsQL, start, ctx.End, size)
	if err != nil {
		p.incBackendErrors(backendVL)
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer vlBody.Close()
	resp, err := response.Format(vlBody, defaultIndex)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "format error")
		return
	}
	resp.ScrollID = req.ScrollID

	// Advance the cursor so the next page picks up after this one. Rows arrive
	// in arbitrary order, so use the maximum _time on the page as the boundary.
	if last := maxHitTime(resp.Hits.Hits); !last.IsZero() {
		p.scrolls.SetCursor(req.ScrollID, last)
	}

	writeJSON(w, http.StatusOK, resp)
}

// maxHitTime returns the latest @timestamp among hits, or the zero time if none
// carry a parseable timestamp. The formatter remaps VL's _time onto @timestamp.
func maxHitTime(hits []response.ESHit) time.Time {
	var max time.Time
	for _, h := range hits {
		raw, ok := h.Source["@timestamp"]
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(raw))
		if err != nil {
			continue
		}
		if max.IsZero() || t.After(max) {
			max = t
		}
	}
	return max
}
