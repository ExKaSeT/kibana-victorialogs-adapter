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

	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

const (
	legacyScrollReason = "Legacy Scroll is unsupported; use search_after"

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
	if isLegacyScrollRequest(r) {
		writeTypedJSONError(w, http.StatusBadRequest, unsupportedFeatureType, legacyScrollReason)
		return
	}
	started := time.Now()
	p.incBackendRequests(backendVL)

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
		p.writeAsyncEnvelope(w, logWireResponse(r, emptySearchResponse(), true), http.StatusOK)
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

	if !isMSearch(r.URL.Path) && hasScrollOption(body) {
		writeTypedJSONError(w, http.StatusBadRequest, unsupportedFeatureType, legacyScrollReason)
		return
	}
	r, cancel, err := searchBudget(r, started, body, false)
	if err != nil {
		writeTypedJSONError(w, http.StatusBadRequest, "illegal_argument_exception", err.Error())
		return
	}
	defer cancel()
	if isMSearch(r.URL.Path) {
		p.handleMSearch(w, r, body)
		return
	}
	if err := searchBudgetError(r.Context()); err != nil {
		p.writeSearchFailure(w, r, err)
		return
	}
	indices := searchIndices(nil, extractIndex(r.URL.Path))
	resolved, mapped, err := p.tenants.ResolveList(indices)
	if err != nil {
		writeTypedJSONError(w, http.StatusBadRequest, unsupportedFeatureType, err.Error())
		return
	}
	if mapped {
		r = r.WithContext(tenant.NewContext(r.Context(), resolved))
	}
	index := strings.Join(indices, ",")
	if strings.HasSuffix(r.URL.Path, "/_async_search") {
		p.handleAsyncSearch(w, r, body, index)
		return
	}

	p.handleSearch(w, r, body, index)
}

// searchOutcome carries the result of executing a translated search; status is
// http.StatusOK on success, otherwise msg holds the error and typ its ES type.
type searchOutcome struct {
	resp       *response.ESSearchResponse
	status     int
	msg        string
	typ        string
	trackTotal bool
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

func (p *Proxy) executeSearch(r *http.Request, body []byte, index string) (out searchOutcome) {
	track := totalHitsSetting(r, body)
	trackTotal := track != false
	defer func() {
		out = p.completedSearch(r.Context(), out)
		out.trackTotal = trackTotal
	}()
	translationStart := time.Now()
	page, err := parseLogPage(r, body)
	if err != nil {
		p.incTranslationErrors(translationErrParse)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: "illegal_argument_exception"}
	}
	specs, err := query.ParseAggs(body)
	if err != nil {
		p.incTranslationErrors(translationErrParse)
		return searchOutcome{status: http.StatusBadRequest, msg: "invalid aggregation structure", typ: "status_exception"}
	}
	fieldsByIndex, err := p.metadata.LogFields(r.Context(), index, p.logIndexMappings(index))
	if err != nil {
		return p.searchFailure(r.Context(), err)
	}
	if err := searchBudgetError(r.Context()); err != nil {
		return p.searchFailure(r.Context(), err)
	}
	aliases := keywordSubfields(fieldsByIndex)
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
	if err := validateTopHitsSort(specs); err != nil {
		p.incTranslationErrors(translationErrUnsupported)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: unsupportedFeatureType}
	}

	translator := p.logTranslator(index, fieldTypes, metadata.StreamLabels(fieldsByIndex), aliases)
	logsql, pageFilter, err := translator.SearchFilters(stripped)
	noMatches := errors.Is(err, query.ErrMatchNone)
	if err != nil && !noMatches {
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}
	ordered := page.size > 0 && page.requiresOrdering()
	var selection logTimePage
	if ordered {
		selection, err = discoverTimePage(page)
		if err != nil {
			return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: unsupportedFeatureType}
		}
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
		return p.executeTopHits(r, logsql, tr, th, index, aliases)
	}

	// The agg plan is validated before any VL fetch: an unsupported agg fails
	// the whole request — no partial results, no wasted backend roundtrip.
	queries, annotated, err := query.BuildAggPlan(logsql, query.AggPlanOpts{
		Tr: translator, Start: tr.Start, End: tr.End, FieldTypes: fieldTypes, KeywordAliases: aliases,
	}, specs)
	if err != nil {
		cat, typ := classifyTranslationErr(err)
		p.incTranslationErrors(cat)
		p.logUnsupported(r, err)
		return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: typ}
	}

	countFromHistogram := track == true && page.size == 0 && strings.HasSuffix(r.URL.Path, "/_async_search") &&
		!query.HasPipeline(logsql) && len(queries) == 1 && len(annotated) == 1 && annotated[0].CountsAllHits()
	// Hits are capped at the ES "size". The exact total needs a separate count
	// when neither the page fetch nor the histogram accounts for every match.
	resp := emptySearchResponse()
	if !noMatches {
		if ordered {
			resp, err = p.fetchDiscoverTimePage(r.Context(), pageFilter, tr, page, index, selection)
		} else {
			resp, err = p.fetchHits(r.Context(), pageFilter, tr, page.size, index)
		}
		if err == nil && trackTotal && !countFromHistogram {
			resp.Hits.Total.Value, err = p.fetchTotalCount(r.Context(), logsql, tr)
		}
		if err != nil {
			return p.searchFailure(r.Context(), err)
		}
		if err := applyHighlights(r.Context(), resp.Hits.Hits, body); err != nil {
			return p.searchFailure(r.Context(), err)
		}
		if !trackTotal {
			// The routed msearch existence probe still uses the page's size.
			// logWireResponse omits this value from untracked search totals.
			resp.Hits.Total.Value = len(resp.Hits.Hits)
		}
	}
	if len(queries) > 0 {
		if err := p.attachAggregations(r, resp, queries, annotated, tr, fieldTypes); err != nil {
			if budgetErr := searchBudgetError(r.Context()); budgetErr != nil {
				return p.searchFailure(r.Context(), budgetErr)
			}
			if errors.Is(err, response.ErrDateHistogramBucketLimit) {
				return searchOutcome{status: http.StatusBadRequest, msg: err.Error(), typ: "too_many_buckets_exception"}
			}
			return p.searchFailure(r.Context(), err)
		}
		if err := p.attachNestedTopHits(r, resp.Aggs, annotated, logsql, tr, index, aliases); err != nil {
			return p.searchFailure(r.Context(), err)
		}
	}
	if countFromHistogram && !noMatches {
		total, ok := histogramHitTotal(resp.Aggs[annotated[0].Name])
		if !ok {
			return p.searchFailure(r.Context(), fmt.Errorf("invalid native histogram total"))
		}
		resp.Hits.Total.Value = total
	}
	return searchOutcome{resp: resp, status: http.StatusOK}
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
	vlBody, err := p.vl.Query(ctx, logsql, tr.Start, tr.End, size)
	if err != nil {
		return nil, err
	}
	defer vlBody.Close()
	return response.Format(vlBody, index)
}

func totalHitsSetting(r *http.Request, body []byte) any {
	// The single-search APIs accept the setting in the URL as well as the
	// body. Kibana sends it as a request parameter for document searches.
	if !isMSearch(r.URL.Path) {
		switch raw := r.URL.Query().Get("track_total_hits"); raw {
		case "true":
			return true
		case "false":
			return false
		default:
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				return n
			}
		}
	}
	var v struct {
		Track any `json:"track_total_hits"`
	}
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	return v.Track
}

func (p *Proxy) fetchTotalCount(ctx context.Context, logsql string, tr query.TimeRange) (int, error) {
	base := logsql
	if base == "" {
		base = "*"
	}
	body, err := p.vl.Query(ctx, base+" | stats count() as count", tr.Start, tr.End, 0)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	return response.ParseTotalCount(body)
}

func (p *Proxy) handleSearch(w http.ResponseWriter, r *http.Request, body []byte, index string) {
	out := p.completedSearch(r.Context(), p.executeSearch(r, body, index))
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	writeJSON(w, http.StatusOK, logWireResponse(r, out.resp, out.trackTotal))
}

type logSearchHits struct {
	response.ESHits
	Total *response.ESTotal `json:"total,omitempty"`
}

type logSearchResponse struct {
	*response.ESSearchResponse
	Hits logSearchHits `json:"hits"`
}

func logWireResponse(r *http.Request, resp *response.ESSearchResponse, trackTotal bool) logSearchResponse {
	hits := logSearchHits{ESHits: resp.Hits}
	total := resp.Hits.Total
	total.AsInt = r.URL.Query().Get("rest_total_hits_as_int") == "true"
	if trackTotal {
		hits.Total = &total
	} else if total.AsInt {
		// Elasticsearch's legacy integer representation uses -1 for an unknown total.
		total.Value = -1
		hits.Total = &total
	}
	return logSearchResponse{ESSearchResponse: resp, Hits: hits}
}

// handleAsyncSearch runs the search synchronously and returns it wrapped in the
// _async_search envelope (already complete), which is how Kibana Discover queries.
func (p *Proxy) handleAsyncSearch(w http.ResponseWriter, r *http.Request, body []byte, index string) {
	out := p.completedSearch(r.Context(), p.executeSearch(r, body, index))
	if out.status != http.StatusOK {
		writeTypedJSONError(w, out.status, out.typ, out.msg)
		return
	}
	p.writeAsyncEnvelope(w, logWireResponse(r, out.resp, out.trackTotal), http.StatusOK)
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

func (p *Proxy) writeAsyncEnvelope(w http.ResponseWriter, resp logSearchResponse, completion int) {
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
		rows, err := p.fetchAggRows(r, q, window)
		if err != nil {
			return err
		}
		if err := searchBudgetError(r.Context()); err != nil {
			return err
		}
		results[q.Key()] = rows
	}
	aggs, err := response.FormatAggsMulti(r.Context(), results, toAggInfo(annotated, fieldTypes))
	if err != nil {
		return fmt.Errorf("format aggregations: %w", err)
	}
	resp.Aggs = aggs
	return nil
}

func (p *Proxy) fetchAggRows(r *http.Request, q query.AggQuery, tr query.TimeRange) ([]response.AggRow, error) {
	body, err := p.vl.Query(r.Context(), q.LogsQL, tr.Start, tr.End, 0)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	for _, part := range q.Parts {
		if strings.HasPrefix(part, "_time:") {
			return response.ParseNativeHistogramRows(body)
		}
	}
	return response.ParseAggRows(body)
}

func toAggInfo(specs []query.AggSpec, fieldTypes map[string]string) []response.AggSpecInfo {
	out := make([]response.AggSpecInfo, 0, len(specs))
	for _, s := range specs {
		out = append(out, response.AggSpecInfo{
			Name: s.Name, Kind: s.Kind, Field: s.BackendField(),
			Alias: s.Alias, GroupPart: s.GroupPart,
			SampleGroupPart: s.SampleGroupPart,
			Size:            s.Size, Percents: s.Percents,
			Conds: s.Conds, CondLabels: s.CondLabels,
			Raw:            s.Raw,
			SubAggs:        toAggInfo(s.SubAggs, fieldTypes),
			FieldType:      fieldTypes[s.Field],
			DateHistogram:  s.DateHistogram,
			CompositeTypes: s.CompositeTypes,
			GroupFields:    s.GroupFields,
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
		if err := searchBudgetError(r.Context()); err != nil {
			failure := p.searchFailure(r.Context(), err)
			responses = append(responses, msearchError(failure.status, failure.typ, failure.msg))
			continue
		}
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
	if hasScrollOption(header) || hasScrollOption(body) {
		return msearchError(http.StatusBadRequest, unsupportedFeatureType, legacyScrollReason)
	}
	r, cancel, err := searchBudget(r, time.Now(), body, true)
	if err != nil {
		return msearchError(http.StatusBadRequest, "illegal_argument_exception", err.Error())
	}
	defer cancel()
	if err := searchBudgetError(r.Context()); err != nil {
		failure := p.searchFailure(r.Context(), err)
		return msearchError(failure.status, failure.typ, failure.msg)
	}
	indices, ignoreUnavailable, err := parseMSearchHeader(header, extractIndex(r.URL.Path))
	if err != nil {
		return msearchError(http.StatusBadRequest, "illegal_argument_exception", err.Error())
	}
	resolved, mapped, err := p.tenants.ResolveList(indices)
	if err != nil {
		return msearchError(http.StatusBadRequest, unsupportedFeatureType, err.Error())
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
		if err == nil {
			err = searchBudgetError(r.Context())
		}
		if err != nil {
			failure := p.searchFailure(r.Context(), err)
			return msearchError(failure.status, failure.typ, failure.msg)
		}
		if !exists {
			return msearchIndexNotFound(index)
		}
	}
	if err := searchBudgetError(r.Context()); err != nil {
		failure := p.searchFailure(r.Context(), err)
		return msearchError(failure.status, failure.typ, failure.msg)
	}
	return logWireResponse(r, out.resp, out.trackTotal)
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
