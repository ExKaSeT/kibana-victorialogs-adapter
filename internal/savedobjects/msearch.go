package savedobjects

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
)

// searchIndices runs a search across a (possibly comma-separated) list of
// indices/aliases, merging the hits. Missing indices are skipped (Kibana sends
// ignore_unavailable), so an unknown index yields an empty result, not a 404.
func (h *Handler) searchIndices(list string, body []byte) (*SearchResponse, error) {
	var req struct {
		Query        map[string]any  `json:"query"`
		From         int             `json:"from"`
		Size         *int            `json:"size"`
		Aggs         json.RawMessage `json:"aggs"`
		Aggregations json.RawMessage `json:"aggregations"`
		SearchAfter  []any           `json:"search_after"`
	}
	_ = json.Unmarshal(body, &req)

	var all []Hit
	for _, idx := range h.Store.MatchIndices(list) {
		hits, err := h.Store.MatchHits(idx, req.Query)
		if err != nil {
			var uqe *unsupportedQueryError
			if errors.As(err, &uqe) {
				return nil, uqe
			}
			continue
		}
		all = append(all, hits...)
	}
	// Stable order by _id; hits carry sort:[_id] so search_after can page.
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	total := len(all)

	resp := &SearchResponse{
		Shards: map[string]int{"total": 1, "successful": 1, "failed": 0},
		Hits:   Hits{Total: Total{Value: total, Relation: "eq"}},
	}
	// Aggregations run over the full matched set, independent of paging.
	if aggs := firstRawAggs(req.Aggs, req.Aggregations); len(aggs) > 0 {
		var parsed map[string]json.RawMessage
		if json.Unmarshal(aggs, &parsed) == nil {
			resp.Aggregations = computeAggregations(parsed, recordsFromHits(all))
		}
	}

	// Page the hits: search_after (used by saved-object migration) then from/size.
	hits := all
	if len(req.SearchAfter) > 0 {
		after := fmt.Sprint(req.SearchAfter[len(req.SearchAfter)-1])
		cut := make([]Hit, 0, len(all))
		for _, hit := range all {
			if hit.ID > after {
				cut = append(cut, hit)
			}
		}
		hits = cut
	}
	size := defaultSearchSize
	if req.Size != nil {
		size = *req.Size
	}
	page := paginate(hits, req.From, size)
	resp.Hits.MaxScore = scoreOrZero(len(page))
	resp.Hits.Hits = page
	return resp, nil
}

func firstRawAggs(a, b json.RawMessage) json.RawMessage {
	if len(a) > 0 {
		return a
	}
	return b
}

// msearch handles POST /<index>/_msearch (NDJSON header/body pairs). Each pair's
// header may override the index; otherwise the URL index is used.
func (h *Handler) msearch(w http.ResponseWriter, r *http.Request, urlIndex string) {
	body, _ := readAll(r)
	lines := splitNDJSONLines(body)
	intTotal := wantsIntTotal(r)

	responses := make([]any, 0, len(lines)/2)
	for i := 0; i+1 < len(lines); i += 2 {
		idx := msearchIndex(lines[i], urlIndex)
		resp, err := h.searchIndices(idx, lines[i+1])
		if err != nil {
			responses = append(responses, map[string]any{
				"error":  map[string]any{"type": "unsupported_feature", "reason": err.Error()},
				"status": http.StatusBadRequest,
			})
			continue
		}
		item := searchBody(resp, intTotal)
		item["status"] = http.StatusOK
		responses = append(responses, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"responses": responses})
}

// wantsIntTotal reports whether the caller set rest_total_hits_as_int=true.
// Kibana's saved-object client does and then reads hits.total as a plain int.
func wantsIntTotal(r *http.Request) bool {
	return r.URL.Query().Get("rest_total_hits_as_int") == "true"
}

// renderSearch writes an ES _search response, honoring rest_total_hits_as_int.
func renderSearch(w http.ResponseWriter, r *http.Request, resp *SearchResponse) {
	writeJSON(w, http.StatusOK, searchBody(resp, wantsIntTotal(r)))
}

// searchBody builds the _search response body; total is a plain int when
// intTotal is set, otherwise the ES {value, relation} object.
func searchBody(resp *SearchResponse, intTotal bool) map[string]any {
	var total any = resp.Hits.Total
	if intTotal {
		total = resp.Hits.Total.Value
	}
	body := map[string]any{
		"took": resp.Took, "timed_out": resp.TimedOut, "_shards": resp.Shards,
		"hits": map[string]any{
			"total":     total,
			"max_score": resp.Hits.MaxScore,
			"hits":      resp.Hits.Hits,
		},
	}
	if len(resp.Aggregations) > 0 {
		body["aggregations"] = resp.Aggregations
	}
	return body
}

// msearchIndex reads the {"index": ...} override from an _msearch header line,
// falling back to the URL index. index may be a string or an array of strings.
func msearchIndex(header []byte, fallback string) string {
	var hdr struct {
		Index any `json:"index"`
	}
	if json.Unmarshal(header, &hdr) != nil {
		return fallback
	}
	switch v := hdr.Index.(type) {
	case string:
		if v != "" {
			return v
		}
	case []any:
		if len(v) > 0 {
			if s, ok := v[0].(string); ok {
				return s
			}
		}
	}
	return fallback
}

// mget handles POST /_mget and POST /<index>/_mget (multi-get). The body is
// {"docs":[{_index,_id}]} or {"ids":[...]} with the URL index.
func (h *Handler) mget(w http.ResponseWriter, r *http.Request, urlIndex string) {
	body, _ := readAll(r)
	var req struct {
		Docs []struct {
			Index string `json:"_index"`
			ID    string `json:"_id"`
		} `json:"docs"`
		IDs []string `json:"ids"`
	}
	_ = json.Unmarshal(body, &req)

	get := func(index, id string) map[string]any {
		if index == "" {
			index = urlIndex
		}
		index = h.Store.ResolveIndex(index)
		rec, err := h.Store.Get(index, id)
		if err != nil || rec == nil {
			return map[string]any{"_index": index, "_id": id, "found": false}
		}
		return map[string]any{
			"_index": index, "_id": id, "_version": rec.Version,
			"_seq_no": rec.SeqNo, "_primary_term": rec.PrimaryTerm,
			"found": true, "_source": json.RawMessage(rec.Source),
		}
	}

	docs := make([]any, 0, len(req.Docs)+len(req.IDs))
	for _, d := range req.Docs {
		docs = append(docs, get(d.Index, d.ID))
	}
	for _, id := range req.IDs {
		docs = append(docs, get(urlIndex, id))
	}
	writeJSON(w, http.StatusOK, map[string]any{"docs": docs})
}

func splitNDJSONLines(body []byte) [][]byte {
	var out [][]byte
	for _, line := range bytes.Split(body, []byte("\n")) {
		if t := bytes.TrimSpace(line); len(t) > 0 {
			out = append(out, t)
		}
	}
	return out
}

func readAll(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r.Body)
	return buf.Bytes(), err
}
