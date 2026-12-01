package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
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

	if strings.HasPrefix(r.URL.Path, "/_query") {
		p.handleESQL(w, r)
		return
	}

	// A standalone search uses the URL index. Batch entries resolve their own
	// index after the NDJSON header has been parsed.
	if !isMSearch(r.URL.Path) {
		if t, ok := p.tenants.Resolve(extractIndex(r.URL.Path)); ok {
			r = r.WithContext(tenant.NewContext(r.Context(), t))
		}
	}

	// Async-search status/cancel requests carry no body.
	if strings.HasPrefix(r.URL.Path, "/_async_search/") {
		if r.Method == http.MethodDelete {
			writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
			return
		}
		p.writeAsyncEnvelope(w, logWireResponse(r, emptySearchResponse()), http.StatusOK)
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
	var valueErr *query.FieldValueError
	if errors.As(err, &valueErr) {
		return translationErrParse, valueErr.Type
	}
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

func (p *Proxy) executeSearch(r *http.Request, body []byte, index string) searchOutcome {
	translationStart := time.Now()
	page, err := parseLogPage(r, body)
	if err != nil {
		p.incTranslationErrors(translationErrParse)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: "illegal_argument_exception"}
	}
	if r.URL.Query().Get("scroll") != "" {
		if page.from != 0 || len(page.after) > 0 || page.collapse != "" {
			return searchOutcome{status: http.StatusBadRequest, msg: "scroll cannot be combined with from, search_after or collapse", typ: "illegal_argument_exception"}
		}
		// Legacy scroll continues by increasing timestamp, so its first page
		// must still use the backend order it expects.
		page.sort = nil
	}
	fieldsByIndex := p.metadata.LogFields(index, p.logIndexMappings(index))
	r = r.WithContext(withKeywordSubfields(r.Context(), fieldsByIndex))
	fieldTypes := logFieldTypes(fieldsByIndex)
	if page.requiresOrdering() {
		applyLogSortMapping(fieldTypes, &page)
		if err := validateLogCursor(page); err != nil {
			return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: "illegal_argument_exception"}
		}
	}
	stripped, tr, err := query.ExtractTimeRange(body)
	if err != nil {
		stripped = body
	}
	specs, _ := query.ParseAggs(stripped)

	translator := p.logTranslatorWithFieldTypes(index, fieldTypes, keywordSubfieldNames(r.Context())...)
	logsql, err := translator.Translate(stripped)
	noMatches := errors.Is(err, query.ErrMatchNone)
	if err != nil && !noMatches {
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}
	if noMatches {
		if len(specs) == 0 {
			return searchOutcome{resp: emptySearchResponse(), status: http.StatusOK}
		}
		// Aggregations can still return buckets (for example, extended bounds
		// and global aggregations) when there are no matching hits.
		logsql = "NOT *"
	}
	p.observeTranslationDuration(queryTypeSearch, time.Since(translationStart))

	// A single top-level top_hits is served by fetching the top N docs directly
	// (VL sort by + limit). Nested/mixed top_hits falls through to BuildAggPlan,
	// which rejects it with a typed unsupported_feature.
	if th := topLevelTopHits(specs); th != nil {
		return p.executeTopHits(r, logsql, tr, th, index)
	}

	// The agg plan is validated before any VL fetch: an unsupported agg fails
	// the whole request — no partial results, no wasted backend roundtrip.
	queries, annotated, err := query.BuildAggPlan(logsql, query.AggPlanOpts{
		Tr: translator, Start: tr.Start, End: tr.End, FieldTypes: fieldTypes,
	}, specs)
	if err != nil {
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}

	// Hits are capped at the ES "size" so VL only serializes one page; the true
	// matching total is recovered via a separate count query. Aggregations run on
	// the same (filtered) logsql so buckets respect the query.
	resp := emptySearchResponse()
	if !noMatches {
		trackTotal := trackTotalHits(body)
		selection, native := discoverTimePage(page)
		if native {
			resp, err = p.fetchDiscoverTimePage(r.Context(), logsql, tr, page, index, selection)
			if err == nil && trackTotal {
				resp.Hits.Total.Value, err = p.fetchTotalCount(r.Context(), logsql, tr)
			}
		} else {
			resp, err = p.fetchPage(r.Context(), logsql, tr, page, index)
		}
		if err != nil {
			p.incBackendErrors(backendVL)
			return searchOutcome{status: http.StatusBadGateway, msg: err.Error()}
		}
		applyHighlights(resp.Hits.Hits, body)
		if trackTotal {
			if !page.requiresOrdering() || page.size == 0 {
				resp.Hits.Total = response.ESTotal{Value: p.totalCount(r.Context(), logsql, tr), Relation: "eq"}
			}
		} else {
			resp.Hits.Total.Value = len(resp.Hits.Hits)
		}
	}
	if len(queries) > 0 {
		if err := p.attachAggregations(r, resp, queries, annotated, tr, fieldTypes); err != nil {
			if errors.Is(err, response.ErrDateHistogramBucketLimit) {
				return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: "too_many_buckets_exception"}
			}
			return searchOutcome{status: http.StatusBadGateway, msg: err.Error()}
		}
		p.attachNestedTopHits(r, resp.Aggs, annotated, logsql, tr, index)
	}
	if r.URL.Query().Get("scroll") != "" {
		logsql = materializeKeywordSubfields(logsql, keywordSubfields(r.Context()), true)
	}
	return searchOutcome{resp: resp, logsql: logsql, tr: tr, status: http.StatusOK}
}

func (p *Proxy) fetchPage(ctx context.Context, logsql string, tr query.TimeRange, page logPage, index string) (*response.ESSearchResponse, error) {
	if page.size == 0 || !page.requiresOrdering() {
		return p.fetchHits(ctx, logsql, tr, page.size, index)
	}
	body, err := p.queryLogs(ctx, logsql, tr.Start, tr.End, 0, true)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	hits, total, err := orderLogHits(page, func(visit func(response.ESHit) error) error {
		return response.ScanHits(body, index, visit)
	})
	if err != nil {
		return nil, err
	}
	return logPageResponse(hits, total), nil
}

func logPageResponse(hits []response.ESHit, total int) *response.ESSearchResponse {
	result := emptySearchResponse()
	result.Hits.Total.Value = total
	if len(hits) > 0 {
		result.Hits.Hits = hits
		result.Hits.MaxScore = hits[0].Score
	}
	return result
}

// fetchHits runs the translated logsql capped at size rows and formats it as an
// ES response. size == 0 (an ES "aggs/count only" request) fetches no hits.
func (p *Proxy) fetchHits(ctx context.Context, logsql string, tr query.TimeRange, size int, index string) (*response.ESSearchResponse, error) {
	if size == 0 {
		return emptySearchResponse(), nil
	}
	vlBody, err := p.queryLogs(ctx, logsql, tr.Start, tr.End, size, true)
	if err != nil {
		return nil, err
	}
	defer vlBody.Close()
	return response.Format(vlBody, index)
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
	n, err := p.fetchTotalCount(ctx, logsql, tr)
	if err != nil {
		p.incBackendErrors(backendVL)
		return 0
	}
	return n
}

func (p *Proxy) fetchTotalCount(ctx context.Context, logsql string, tr query.TimeRange) (int, error) {
	base := logsql
	if base == "" {
		base = "*"
	}
	body, err := p.queryLogs(ctx, base+" | stats count() as count", tr.Start, tr.End, 0, false)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	return response.ParseTotalCount(body)
}

func (p *Proxy) handleSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	if p.shouldStream(r, body) {
		p.handleStreamSearch(w, r, body)
		return
	}
	out := p.executeSearch(r, body, extractIndex(r.URL.Path))
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	if scroll := r.URL.Query().Get("scroll"); scroll != "" && p.scrolls != nil {
		page, _ := parseLogPage(r, body)
		ctx := p.scrolls.New(out.logsql, out.tr.Start, out.tr.End, page.size)
		out.resp.ScrollID = ctx.ID
		// Seed the cursor with the maximum _time on the first page so the next
		// continuation resumes just past it instead of re-reading page one.
		if last := maxHitTime(out.resp.Hits.Hits); !last.IsZero() {
			p.scrolls.SetCursor(ctx.ID, last)
		}
	}
	writeJSON(w, http.StatusOK, logWireResponse(r, out.resp))
}

func logWireResponse(r *http.Request, resp *response.ESSearchResponse) *response.ESSearchResponse {
	resp.Hits.Total.AsInt = r.URL.Query().Get("rest_total_hits_as_int") == "true"
	return resp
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
	page, err := parseLogPage(r, body)
	return err == nil && !page.requiresOrdering() && page.size >= p.streamThreshold &&
		r.URL.Query().Get("rest_total_hits_as_int") != "true" && readHighlight(body) == nil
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
	index := extractIndex(r.URL.Path)
	fieldsByIndex := p.metadata.LogFields(index, p.logIndexMappings(index))
	r = r.WithContext(withKeywordSubfields(r.Context(), fieldsByIndex))
	logsql, err := p.logTranslatorWithFieldTypes(index, logFieldTypes(fieldsByIndex), keywordSubfieldNames(r.Context())...).Translate(stripped)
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

	page, _ := parseLogPage(r, body)
	vlBody, err := p.queryLogs(r.Context(), logsql, tr.Start, tr.End, page.size, true)
	if err != nil {
		p.incBackendErrors(backendVL)
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer vlBody.Close()

	w.Header().Set("Content-Type", "application/json")
	if _, err := response.StreamSearch(w, vlBody, index, total); err != nil {
		// The envelope is already on the wire; all we can do is log.
		p.incBackendErrors(backendVL)
		p.logger.Error("stream search", "error", err)
	}
}

// handleAsyncSearch runs the search synchronously and returns it wrapped in the
// _async_search envelope (already complete), which is how Kibana Discover queries.
func (p *Proxy) handleAsyncSearch(w http.ResponseWriter, r *http.Request, body []byte) {
	out := p.executeSearch(r, body, extractIndex(r.URL.Path))
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	p.writeAsyncEnvelope(w, logWireResponse(r, out.resp), http.StatusOK)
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
func (p *Proxy) attachAggregations(r *http.Request, resp *response.ESSearchResponse, queries []query.AggQuery, annotated []query.AggSpec, tr query.TimeRange, fieldTypes map[string]string) error {
	results := make(map[string][]response.AggRow, len(queries))
	for _, q := range queries {
		window := tr
		if q.IgnoreTime {
			window = query.TimeRange{}
		}
		rows, ok := p.fetchAggRows(r, q.LogsQL, window)
		if !ok {
			return fmt.Errorf("aggregation backend query failed")
		}
		results[q.Key()] = rows
	}
	aggs, err := response.FormatAggsMulti(results, toAggInfo(annotated, fieldTypes))
	if err != nil {
		return fmt.Errorf("format aggregations: %w", err)
	}
	resp.Aggs = aggs
	return nil
}

func (p *Proxy) fetchAggRows(r *http.Request, logsql string, tr query.TimeRange) ([]response.AggRow, bool) {
	body, err := p.queryLogs(r.Context(), logsql, tr.Start, tr.End, 0, false)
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

func toAggInfo(specs []query.AggSpec, fieldTypes map[string]string) []response.AggSpecInfo {
	out := make([]response.AggSpecInfo, 0, len(specs))
	for _, s := range specs {
		out = append(out, response.AggSpecInfo{
			Name: s.Name, Kind: s.Kind, Field: s.Field,
			Alias: s.Alias, GroupPart: s.GroupPart,
			Size: s.Size, Percents: s.Percents,
			Conds: s.Conds, CondLabels: s.CondLabels,
			Raw:            s.Raw,
			SubAggs:        toAggInfo(s.SubAggs, fieldTypes),
			FieldType:      fieldTypes[s.Field],
			DateHistogram:  s.DateHistogram,
			CompositeTypes: s.CompositeTypes,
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
		responses = append(responses, p.translateMSearchPair(r, lines[i], lines[i+1]))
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
func (p *Proxy) translateMSearchPair(r *http.Request, header, body json.RawMessage) any {
	indices, ignoreUnavailable, err := parseMSearchHeader(header, extractIndex(r.URL.Path))
	if err != nil {
		return msearchError(http.StatusBadRequest, "illegal_argument_exception", err.Error())
	}
	resolved, mapped := p.tenants.Resolve(indices[0])
	for _, index := range indices[1:] {
		other, ok := p.tenants.Resolve(index)
		if other != resolved {
			return msearchError(http.StatusBadRequest, unsupportedFeatureType, "msearch item spans VictoriaLogs tenants")
		}
		mapped = mapped || ok
	}
	if mapped {
		r = r.WithContext(tenant.NewContext(r.Context(), resolved))
	}
	out := p.executeSearch(r, body, strings.Join(indices, ","))
	if out.status != http.StatusOK {
		return msearchError(out.status, out.typ, out.msg)
	}
	index := indices[0]
	ignoreMissing, _ := strconv.ParseBool(r.URL.Query().Get("ignore_unavailable"))
	if ignoreUnavailable != nil {
		ignoreMissing = *ignoreUnavailable
	}
	if len(indices) == 1 && mapped && resolved != (tenant.Tenant{}) &&
		out.resp.Hits.Total.Value == 0 && !ignoreMissing &&
		index != defaultIndex && index != "_all" && !strings.ContainsAny(index, "*?[") {
		exists, err := p.routedLogIndexExists(r.Context(), index)
		if err != nil {
			p.incBackendErrors(backendVL)
			p.logger.Warn("check routed log index", "index", index, "error", err)
			return msearchError(http.StatusBadGateway, "", "failed to check log index")
		}
		if !exists {
			return msearchIndexNotFound(index)
		}
	}
	return logWireResponse(r, out.resp)
}

// A tenant can have no data in the search window, or the query can filter out
// every log. Check for any retained row independently of the search filters.
func (p *Proxy) routedLogIndexExists(ctx context.Context, index string) (bool, error) {
	if p.savedobjects != nil {
		meta := p.savedobjects.Store.IndexMeta(index)
		if meta.Declared || len(meta.Mappings) > 0 {
			return true, nil
		}
	}
	body, err := p.vl.Query(ctx, "* | fields _time", time.Time{}, time.Time{}, 1)
	if err != nil {
		return false, err
	}
	defer body.Close()
	_, err = bufio.NewReader(body).ReadByte()
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return err == nil, err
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

	writeJSON(w, http.StatusOK, logWireResponse(r, resp))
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
