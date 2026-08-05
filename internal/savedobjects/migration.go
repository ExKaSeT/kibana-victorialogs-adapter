package savedobjects

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// This file implements the Elasticsearch endpoints Kibana's saved-object
// migration v2 state machine drives beyond plain CRUD: write blocks, clone,
// reindex, point-in-time and the tasks API. They operate over the BoltDB store
// so a fresh Kibana can migrate against the adapter with no Elasticsearch.

// blockWrite handles PUT /<index>/_block/write (SET_TEMP_WRITE_BLOCK). The store
// has no write-blocking, so this is an acknowledgement.
func (h *Handler) blockWrite(w http.ResponseWriter, idx string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged":        true,
		"shards_acknowledged": true,
		"indices":             []map[string]any{{"name": idx, "blocked": true}},
	})
}

// clone handles POST /<src>/_clone/<target> (CLONE_TEMP_TO_TARGET), copying docs
// and metadata and applying any aliases/settings from the request body.
func (h *Handler) clone(w http.ResponseWriter, r *http.Request, src, target string) {
	if target == "" {
		writeErr(w, http.StatusBadRequest, "illegal_argument_exception", "clone target required")
		return
	}
	if err := h.Store.CloneIndex(src, target); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	var spec struct {
		Settings json.RawMessage            `json:"settings"`
		Aliases  map[string]json.RawMessage `json:"aliases"`
	}
	if body, _ := io.ReadAll(r.Body); len(body) > 0 {
		_ = json.Unmarshal(body, &spec)
	}
	if len(spec.Settings) > 0 {
		_ = h.Store.SetIndexMeta(target, IndexMeta{Settings: spec.Settings})
	}
	for alias := range spec.Aliases {
		_ = h.Store.SetAlias(alias, target)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged": true, "shards_acknowledged": true, "index": target,
	})
}

// reindex handles POST /_reindex by copying documents source.index -> dest.index.
func (h *Handler) reindex(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source struct {
			Index string `json:"index"`
		} `json:"source"`
		Dest struct {
			Index string `json:"index"`
		} `json:"dest"`
	}
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &req)
	n, err := h.Store.CopyDocs(h.Store.ResolveIndex(req.Source.Index), req.Dest.Index)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, reindexResult(n))
}

// openPIT handles POST /<index>/_pit. The id encodes the index so the following
// pit-based root _search can resolve the target.
func (h *Handler) openPIT(w http.ResponseWriter, idx string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"id": base64.StdEncoding.EncodeToString([]byte(idx)),
	})
}

// pitSearch handles POST /_search carrying a pit (OUTDATED_DOCUMENTS_SEARCH).
func (h *Handler) pitSearch(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		PIT struct {
			ID string `json:"id"`
		} `json:"pit"`
	}
	_ = json.Unmarshal(body, &req)
	intTotal := wantsIntTotal(r)
	idx := decodePITIndex(req.PIT.ID)
	if idx == "" || !h.Store.IndexExists(idx) {
		writeJSON(w, http.StatusOK, emptySearch(req.PIT.ID, intTotal))
		return
	}
	// Delegate to searchIndices so the query, search_after paging and aggs apply.
	resp, err := h.searchIndices(idx, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unsupported_feature", err.Error())
		return
	}
	out := searchBody(resp, intTotal)
	out["pit_id"] = req.PIT.ID
	writeJSON(w, http.StatusOK, out)
}

// updateByQuery handles POST /<index>/_update_by_query. Migration runs it async
// (wait_for_completion=false) and polls _tasks; we hand back a task id.
func (h *Handler) updateByQuery(w http.ResponseWriter, r *http.Request, idx string) {
	if r.URL.Query().Get("wait_for_completion") == "false" {
		writeJSON(w, http.StatusOK, map[string]any{"task": "task:" + idx})
		return
	}
	writeJSON(w, http.StatusOK, reindexResult(0))
}

// taskStatus handles GET /_tasks/<id>, always reporting completion.
func (h *Handler) taskStatus(w http.ResponseWriter, path string) {
	id := strings.TrimPrefix(path, "/_tasks/")
	writeJSON(w, http.StatusOK, map[string]any{
		"completed": true,
		"task": map[string]any{
			"id": id, "description": "", "running_time_in_nanos": 0,
			"status": map[string]any{"total": 0, "updated": 0, "created": 0, "deleted": 0, "batches": 0},
		},
		"response": reindexResult(0),
	})
}

func decodePITIndex(id string) string {
	if id == "" {
		return ""
	}
	dec, err := base64.StdEncoding.DecodeString(id)
	if err != nil {
		return ""
	}
	return string(dec)
}

func reindexResult(n int) map[string]any {
	return map[string]any{
		"took": 0, "timed_out": false, "total": n, "updated": 0, "created": n,
		"deleted": 0, "batches": 1, "version_conflicts": 0, "noops": 0,
		"retries": map[string]any{"bulk": 0, "search": 0}, "failures": []any{},
	}
}

func emptySearch(pitID string, intTotal bool) map[string]any {
	var total any = map[string]any{"value": 0, "relation": "eq"}
	if intTotal {
		total = 0
	}
	return map[string]any{
		"took": 0, "timed_out": false, "pit_id": pitID,
		"_shards": map[string]any{"total": 1, "successful": 1, "skipped": 0, "failed": 0},
		"hits":    map[string]any{"total": total, "max_score": nil, "hits": []any{}},
	}
}
