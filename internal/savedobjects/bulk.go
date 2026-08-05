package savedobjects

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const bulkMaxLineBytes = 10 * 1024 * 1024

// BulkResponse mirrors ES bulk response.
type BulkResponse struct {
	Took   int                      `json:"took"`
	Errors bool                     `json:"errors"`
	Items  []map[string]BulkItemRes `json:"items"`
}

type BulkItemRes struct {
	Index       string   `json:"_index"`
	ID          string   `json:"_id"`
	Version     int64    `json:"_version,omitempty"`
	Result      string   `json:"result,omitempty"`
	Status      int      `json:"status"`
	SeqNo       int64    `json:"_seq_no,omitempty"`
	PrimaryTerm int64    `json:"_primary_term,omitempty"`
	Error       *ErrInfo `json:"error,omitempty"`
}

// Bulk processes an NDJSON bulk request body.
func (h *Handler) Bulk(defaultIndex string, body io.Reader) (*BulkResponse, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), bulkMaxLineBytes)
	resp := &BulkResponse{}
	for scanner.Scan() {
		actionLine := bytes.TrimSpace(scanner.Bytes())
		if len(actionLine) == 0 {
			continue
		}
		// Action metadata may carry non-string fields (require_alias, retry_on_conflict),
		// so decode values as any and read only _index/_id.
		var action map[string]map[string]any
		if err := json.Unmarshal(actionLine, &action); err != nil {
			return nil, fmt.Errorf("bulk action: %w", err)
		}
		for op, meta := range action {
			idx := bulkMetaString(meta, "_index")
			if idx == "" {
				idx = defaultIndex
			}
			id := bulkMetaString(meta, "_id")
			item, err := h.processBulkOp(op, idx, id, scanner)
			if err != nil {
				return nil, err
			}
			if item.Error != nil {
				resp.Errors = true
			}
			resp.Items = append(resp.Items, map[string]BulkItemRes{op: item})
		}
	}
	return resp, scanner.Err()
}

// bulkMetaString reads a string field from bulk action metadata, ignoring
// non-string values (e.g. require_alias, retry_on_conflict).
func bulkMetaString(meta map[string]any, key string) string {
	if s, ok := meta[key].(string); ok {
		return s
	}
	return ""
}

// processBulkOp executes a single bulk operation and returns the per-item
// response. It consumes the source line from scanner for index/create.
// A non-nil error is reserved for malformed input that aborts the whole bulk.
func (h *Handler) processBulkOp(op, idx, id string, scanner *bufio.Scanner) (BulkItemRes, error) {
	item := BulkItemRes{Index: idx, ID: id}
	idx = h.Store.ResolveIndex(idx)
	switch op {
	case "delete":
		if err := h.Store.Delete(idx, id); err != nil {
			item.Status = 500
			item.Error = &ErrInfo{Type: "internal_server_error", Reason: err.Error()}
			return item, nil
		}
		item.Result = "deleted"
		item.Status = 200
		return item, nil
	case "index", "create":
		if !scanner.Scan() {
			return item, fmt.Errorf("bulk: missing source for %s/%s", idx, id)
		}
		src := bytes.TrimSpace(scanner.Bytes())
		if op == "create" {
			if _, err := h.Store.Get(idx, id); err == nil {
				item.Status = 409
				item.Error = &ErrInfo{Type: "version_conflict_engine_exception", Reason: "exists"}
				return item, nil
			}
		}
		rec, err := h.Store.Put(idx, id, json.RawMessage(src))
		if err != nil {
			item.Status = 500
			item.Error = &ErrInfo{Type: "internal_server_error", Reason: err.Error()}
			return item, nil
		}
		item.Version = rec.Version
		item.SeqNo = rec.SeqNo
		item.PrimaryTerm = rec.PrimaryTerm
		item.Result = "created"
		if rec.Version > 1 {
			item.Result = "updated"
		}
		item.Status = 200
		return item, nil
	case "update":
		if !scanner.Scan() {
			return item, fmt.Errorf("bulk: missing source for update %s/%s", idx, id)
		}
		src := bytes.TrimSpace(scanner.Bytes())
		rec, err := h.Store.Update(idx, id, json.RawMessage(src))
		if errors.Is(err, ErrNotFound) {
			if up := upsertDoc(src); up != nil {
				rec, err = h.Store.Put(idx, id, up)
			}
		}
		if err != nil {
			item.Status = 404
			item.Error = &ErrInfo{Type: "document_missing_exception", Reason: id}
			return item, nil
		}
		item.Version = rec.Version
		item.SeqNo = rec.SeqNo
		item.PrimaryTerm = rec.PrimaryTerm
		item.Result = "updated"
		item.Status = 200
		return item, nil
	default:
		item.Status = 400
		item.Error = &ErrInfo{Type: "illegal_argument_exception", Reason: "unsupported op " + op}
		return item, nil
	}
}
