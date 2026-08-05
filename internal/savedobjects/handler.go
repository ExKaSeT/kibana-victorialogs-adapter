package savedobjects

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// okShards is the canonical _shards block returned by _refresh / _count.
var okShards = map[string]int{"total": 1, "successful": 1, "failed": 0}

// Handler is the HTTP entrypoint for saved-object operations.
type Handler struct {
	Store *Store
}

func NewHandler(store *Store) *Handler { return &Handler{Store: store} }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.serveSpecial(w, r) {
		return
	}

	idx, op, id, ok := parsePath(r.URL.Path)
	if !ok {
		writeErr(w, http.StatusNotFound, "no_handler_for_uri_and_method", "unrecognized saved-object path")
		return
	}

	switch op {
	case "_count":
		h.count(w, r, idx)
	case "_search":
		h.search(w, r, idx)
	case "_msearch":
		h.msearch(w, r, idx)
	case "_doc":
		h.dispatchDoc(w, r, h.Store.ResolveIndex(idx), id)
	case "_create":
		h.create(w, r, h.Store.ResolveIndex(idx), id)
	case "_update":
		h.update(w, r, h.Store.ResolveIndex(idx), id)
	case "_mapping":
		h.Mapping(w, r, idx)
	case "_settings":
		h.Settings(w, r, idx)
	case "_block":
		h.blockWrite(w, idx)
	case "_clone":
		h.clone(w, r, idx, id)
	case "_pit":
		h.openPIT(w, h.Store.ResolveIndex(idx))
	case "_update_by_query":
		h.updateByQuery(w, r, h.Store.ResolveIndex(idx))
	case "":
		h.IndexAdmin(w, r, idx)
	default:
		writeErr(w, http.StatusBadRequest, "illegal_argument_exception", "unsupported op "+op)
	}
}

// serveSpecial handles paths that don't follow the /index/op/id shape:
// aliases (root) and any-depth /_bulk or /_refresh suffixes. Returns true
// when the request has been written and ServeHTTP should stop.
func (h *Handler) serveSpecial(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/_reindex" && r.Method == http.MethodPost:
		h.reindex(w, r)
		return true
	case strings.HasPrefix(r.URL.Path, "/_tasks/") && r.Method == http.MethodGet:
		h.taskStatus(w, r.URL.Path)
		return true
	case r.URL.Path == "/_pit" && r.Method == http.MethodDelete:
		writeJSON(w, http.StatusOK, map[string]any{"succeeded": true, "num_freed": 1})
		return true
	case r.URL.Path == "/_search" && r.Method == http.MethodPost:
		h.pitSearch(w, r)
		return true
	case (r.URL.Path == "/_mget" || strings.HasSuffix(r.URL.Path, "/_mget")) && r.Method == http.MethodPost:
		h.mget(w, r, pathIndex(r.URL.Path))
		return true
	case r.URL.Path == "/_aliases" && r.Method == http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		if err := h.Store.ApplyAliases(body); err != nil {
			writeErr(w, http.StatusBadRequest, "parsing_exception", err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
		return true
	case strings.HasPrefix(r.URL.Path, "/_alias"):
		writeJSON(w, http.StatusOK, h.Store.Aliases())
		return true
	case strings.HasSuffix(r.URL.Path, "/_bulk"):
		resp, err := h.Bulk(pathIndex(r.URL.Path), r.Body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "parsing_exception", err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, resp)
		return true
	case strings.HasSuffix(r.URL.Path, "/_refresh"):
		writeJSON(w, http.StatusOK, map[string]any{"_shards": okShards})
		return true
	}
	return false
}

func (h *Handler) count(w http.ResponseWriter, r *http.Request, idx string) {
	body, _ := io.ReadAll(r.Body)
	resp, err := h.searchIndices(idx, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unsupported_feature", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": resp.Hits.Total.Value, "_shards": okShards})
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request, idx string) {
	body, _ := io.ReadAll(r.Body)
	resp, err := h.searchIndices(idx, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unsupported_feature", err.Error())
		return
	}
	renderSearch(w, r, resp)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request, idx, id string) {
	body, _ := io.ReadAll(r.Body)
	rec, err := h.Store.Update(idx, id, body)
	if errors.Is(err, ErrNotFound) {
		// Honor upsert / doc_as_upsert by creating the document.
		if up := upsertDoc(body); up != nil {
			if created, perr := h.Store.Put(idx, id, up); perr == nil {
				writeJSON(w, http.StatusOK, docResponse(idx, id, "created", created))
				return
			}
		}
		writeErr(w, http.StatusNotFound, "document_missing_exception", id)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, docResponse(idx, id, "updated", rec))
}

// upsertDoc returns the document to create when an _update targets a missing doc
// with an upsert clause (or doc_as_upsert), or nil when there is nothing to upsert.
func upsertDoc(body []byte) json.RawMessage {
	var req struct {
		Upsert      json.RawMessage `json:"upsert"`
		Doc         json.RawMessage `json:"doc"`
		DocAsUpsert bool            `json:"doc_as_upsert"`
	}
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	if len(req.Upsert) > 0 {
		return req.Upsert
	}
	if req.DocAsUpsert && len(req.Doc) > 0 {
		return req.Doc
	}
	return nil
}

func (h *Handler) dispatchDoc(w http.ResponseWriter, r *http.Request, idx, id string) {
	switch r.Method {
	case http.MethodGet:
		h.get(w, idx, id)
	case http.MethodPut, http.MethodPost:
		h.put(w, r, idx, id)
	case http.MethodDelete:
		h.delete(w, idx, id)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", r.Method)
	}
}

func (h *Handler) get(w http.ResponseWriter, idx, id string) {
	rec, err := h.Store.Get(idx, id)
	if errors.Is(err, ErrNotFound) {
		writeErr(w, http.StatusNotFound, "index_not_found_exception", idx+"/"+id)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"_index":        idx,
		"_id":           rec.ID,
		"_version":      rec.Version,
		"_seq_no":       rec.SeqNo,
		"_primary_term": rec.PrimaryTerm,
		"_source":       json.RawMessage(rec.Source),
		"found":         true,
	})
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request, idx, id string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "parsing_exception", err.Error())
		return
	}
	defer r.Body.Close()
	rec, err := h.Store.Put(idx, id, body)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, docResponse(idx, id, "updated", rec))
}

func (h *Handler) delete(w http.ResponseWriter, idx, id string) {
	if err := h.Store.Delete(idx, id); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, DocResponse{Index: idx, ID: id, Result: "deleted"})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request, idx, id string) {
	if _, err := h.Store.Get(idx, id); err == nil {
		writeErr(w, http.StatusConflict, "version_conflict_engine_exception", id+" already exists")
		return
	}
	h.put(w, r, idx, id)
}

func docResponse(idx, id, result string, rec *Record) DocResponse {
	return DocResponse{
		Index:       idx,
		ID:          id,
		Version:     rec.Version,
		Result:      result,
		SeqNo:       rec.SeqNo,
		PrimaryTerm: rec.PrimaryTerm,
	}
}

// parsePath splits "/index", "/index/_doc/id", "/index/_create/id",
// "/index/_mapping", "/index/_settings" into (idx, op, id, ok).
// Empty op means a bare index path (e.g. PUT /idx, HEAD /idx).
func parsePath(p string) (string, string, string, bool) {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", "", "", false
	}
	idx := parts[0]
	if len(parts) == 1 {
		return idx, "", "", true
	}
	op := parts[1]
	id := ""
	if len(parts) > 2 {
		id = strings.Join(parts[2:], "/")
	}
	return idx, op, id, true
}

// pathIndex extracts the index name from a path like "/<idx>/_bulk"; empty if root /_bulk.
func pathIndex(p string) string {
	trimmed := strings.TrimPrefix(p, "/")
	slash := strings.Index(trimmed, "/")
	if slash <= 0 {
		return ""
	}
	return trimmed[:slash]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, kind, reason string) {
	writeJSON(w, status, ErrResponse{
		Error:  ErrInfo{Type: kind, Reason: reason},
		Status: status,
	})
}
