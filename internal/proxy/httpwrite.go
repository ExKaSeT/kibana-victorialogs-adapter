package proxy

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status line is already committed; an encode failure here means
		// the client got a truncated/empty body — never let that be silent.
		slog.Error("encode json response", "error", err)
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeTypedJSONError(w, status, "status_exception", msg)
}

// writeTypedJSONError emits an ES-style error body carrying the given type;
// an empty type falls back to status_exception.
func writeTypedJSONError(w http.ResponseWriter, status int, typ, msg string) {
	if typ == "" {
		typ = "status_exception"
	}
	resp := map[string]any{
		"error": map[string]any{
			"root_cause": []map[string]any{{"type": typ, "reason": msg}},
			"type":       typ,
			"reason":     msg,
		},
		"status": status,
	}
	writeJSON(w, status, resp)
}
