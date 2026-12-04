package metadata

import (
	"encoding/json"
	"net/http"
	"strings"

	"example.com/kibana-victorialogs-adapter/internal/cache"
)

const (
	defaultVersion = "8.19.25"
	defaultStream  = "logs"

	// clusterUUID is a stable synthetic identifier reported to ES clients.
	clusterUUID = "victorialogs-adapter0"
	// luceneVersion paired with defaultVersion; ES clients read it from the root info.
	luceneVersion = "9.12.0"
)

// StubHandler processes a single stubbed request and writes the response.
type StubHandler func(w http.ResponseWriter, r *http.Request) error

// AliasConfig maps an ES alias name to VictoriaLogs stream names.
type AliasConfig map[string][]string

// Registry holds stubbed endpoint handlers.
type Registry struct {
	handlers      map[string]StubHandler
	cache         *cache.FieldCache
	aliases       AliasConfig
	streams       []string
	version       string
	indexMappings func() map[string]json.RawMessage
	streamFields  map[string]bool
}

// RegistryConfig holds configuration for creating a Registry.
type RegistryConfig struct {
	Cache         *cache.FieldCache
	Aliases       AliasConfig
	Streams       []string
	Version       string
	IndexMappings func() map[string]json.RawMessage
	StreamFields  []string
}

// NewRegistry creates a stub registry with all metadata endpoint handlers.
func NewRegistry(cfg RegistryConfig) *Registry {
	if cfg.Version == "" {
		cfg.Version = defaultVersion
	}
	if cfg.Streams == nil {
		cfg.Streams = []string{defaultStream}
	}
	if cfg.Aliases == nil {
		cfg.Aliases = AliasConfig{}
	}

	r := &Registry{
		handlers:      make(map[string]StubHandler),
		cache:         cfg.Cache,
		aliases:       cfg.Aliases,
		streams:       cfg.Streams,
		version:       cfg.Version,
		indexMappings: cfg.IndexMappings,
		streamFields:  make(map[string]bool, len(cfg.StreamFields)),
	}
	for _, field := range cfg.StreamFields {
		r.streamFields[field] = true
	}
	r.registerDefaults()
	return r
}

// Handler returns the StubHandler for the given path, or nil if unregistered.
// Index-scoped ops (/<index>/_field_caps, /_stats, /_mapping) match by suffix;
// otherwise falls back to prefix matching so sub-paths (e.g. /_xpack/info) work.
func (r *Registry) Handler(path string) StubHandler {
	if h, ok := r.handlers[path]; ok {
		return h
	}
	switch {
	case strings.HasSuffix(path, "/_field_caps"):
		return r.fieldCaps
	case strings.HasSuffix(path, "/_stats"):
		return r.indexStats
	case strings.HasSuffix(path, "/_mapping"):
		return r.mapping
	}
	for prefix, h := range r.handlers {
		if strings.HasPrefix(path, prefix+"/") || strings.HasPrefix(path, prefix+"?") {
			return h
		}
	}
	return nil
}

// Handlers returns all registered path → handler pairs.
func (r *Registry) Handlers() map[string]StubHandler {
	return r.handlers
}

func (r *Registry) registerDefaults() {
	r.handlers["/"] = r.rootInfo
	r.handlers["/_cluster/health"] = r.clusterHealth
	r.handlers["/_cluster/settings"] = r.clusterSettings
	r.handlers["/_nodes"] = r.nodesInfo
	r.handlers["/_mapping"] = r.mapping
	r.handlers["/_field_caps"] = r.fieldCaps
	r.handlers["/_aliases"] = r.aliasesHandler
	r.handlers["/_cat/indices"] = r.catIndices
	r.handlers["/_xpack"] = r.xpackInfo
	r.handlers["/_license"] = r.licenseInfo
	r.handlers["/_ml"] = r.mlInfo
	r.registerAdmin()
}

// rootInfo serves the Elasticsearch root document. ES 8.x clients (including
// Kibana) read version.number for compatibility and require this endpoint plus
// the X-Elastic-Product header to accept the server as Elasticsearch.
func (r *Registry) rootInfo(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":         "proxy-node-1",
		"cluster_name": clusterName,
		"cluster_uuid": clusterUUID,
		"version": map[string]any{
			"number":                              r.version,
			"build_flavor":                        "default",
			"build_type":                          "docker",
			"build_hash":                          "0",
			"build_date":                          "1970-01-01T00:00:00Z",
			"build_snapshot":                      false,
			"lucene_version":                      luceneVersion,
			"minimum_wire_compatibility_version":  "7.17.0",
			"minimum_index_compatibility_version": "7.0.0",
		},
		"tagline": "You Know, for Search",
	})
	return nil
}

func (r *Registry) xpackInfo(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"build":    map[string]string{"hash": "0", "date": "1970-01-01T00:00:00Z"},
		"license":  map[string]any{"uid": "adapter", "type": "basic", "mode": "basic", "status": "active"},
		"features": map[string]any{"ml": map[string]bool{"available": false, "enabled": false}},
	})
	return nil
}

func (r *Registry) licenseInfo(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"license": map[string]any{"uid": "adapter", "type": "basic", "mode": "basic", "status": "active"},
	})
	return nil
}

func (r *Registry) mlInfo(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"defaults": map[string]any{},
		"limits":   map[string]any{"max_model_memory_limit": "0"},
	})
	return nil
}

func writeJSON(w http.ResponseWriter, statusCode int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(v)
}
