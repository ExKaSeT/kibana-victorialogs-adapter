package proxy

import (
	"net/http"

	adapter "example.com/kibana-victorialogs-adapter"
	"github.com/go-chi/chi/v5"
)

// RegisterOpenAPI mounts GET /openapi.yaml, serving the embedded spec as
// application/yaml.
func RegisterOpenAPI(r chi.Router) {
	r.Get("/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(adapter.OpenAPISpec)
	})
}
