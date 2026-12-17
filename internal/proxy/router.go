package proxy

import (
	"net/http"
	"strings"
)

type RouteType int

const (
	RouteSavedObject RouteType = iota
	RouteLogQuery
	RouteMetadata
	RouteSecurity
	RouteDefault
)

func (r RouteType) String() string {
	switch r {
	case RouteSavedObject:
		return "saved_object"
	case RouteLogQuery:
		return "log_query"
	case RouteMetadata:
		return "metadata"
	case RouteSecurity:
		return "security"
	case RouteDefault:
		return "default"
	default:
		return "unknown"
	}
}

type Classifier interface {
	Classify(r *http.Request) RouteType
}

type PathClassifier struct{}

func NewPathClassifier() *PathClassifier {
	return &PathClassifier{}
}

func (c *PathClassifier) Classify(r *http.Request) RouteType {
	path := r.URL.Path

	// Keep service-index searches on the saved-object route. Root scroll
	// opens and explicit continuation/clear endpoints still require rejection.
	if isSavedObject(path) && !isLegacyScrollEndpoint(path) &&
		(path != "/_search" || !r.URL.Query().Has("scroll")) {
		return RouteSavedObject
	}
	if isLegacyScrollRequest(r) {
		return RouteLogQuery
	}
	if strings.HasPrefix(path, "/_security") {
		return RouteSecurity
	}
	if isLogQuery(path, r.Method) {
		return RouteLogQuery
	}
	// Bare PUT /{index} (index creation) for non-saved-object indices is
	// acknowledged by the metadata route — clears Kibana's plugin-index boot
	// warnings (.apm-agent-configuration, .asset-criticality-*).
	if isBareIndexCreate(r.Method, path) {
		return RouteMetadata
	}
	if _, ok := indexWriteOp(r.Method, path); ok {
		return RouteMetadata
	}
	if isIndexSettingsUpdate(r.Method, path) || isESQLAutocompleteMetadata(r.Method, path) {
		return RouteMetadata
	}
	if path == "/" || isMetadata(path) {
		return RouteMetadata
	}
	return RouteDefault
}

func isLegacyScrollRequest(r *http.Request) bool {
	path := r.URL.Path
	if isLegacyScrollEndpoint(path) {
		return true
	}
	return r.URL.Query().Has("scroll") && (strings.HasSuffix(path, "/_search") ||
		strings.HasSuffix(path, "/_async_search") || isMSearch(path))
}

func isLegacyScrollEndpoint(path string) bool {
	const endpoint = "/_search/scroll"
	if path == endpoint || strings.HasPrefix(path, endpoint+"/") {
		return true
	}
	// Also recognize the former index-scoped continuation route.
	_, rest, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return ok && ("/"+rest == endpoint || strings.HasPrefix("/"+rest, endpoint+"/"))
}

func requestLogPath(path string) string {
	if isLegacyScrollEndpoint(path) {
		return "/_search/scroll"
	}
	return path
}

func isSavedObject(path string) bool {
	if strings.HasPrefix(path, "/.kibana") || strings.HasPrefix(path, "/api/saved_objects") {
		return true
	}
	// Saved-object index/migration operations handled by the BoltDB store. Root
	// /_search (with a pit) and /_bulk carry the index in the body, so they have
	// no index segment and must be claimed here before the log-query route.
	if strings.HasPrefix(path, "/_alias") || strings.HasPrefix(path, "/_tasks") {
		return true
	}
	switch path {
	case "/_pit", "/_reindex", "/_search", "/_bulk", "/_mget":
		return true
	}
	return false
}

func isLogQuery(path string, method string) bool {
	// ES|QL has its own translator and response format.
	if strings.HasPrefix(path, "/_query") {
		return true
	}
	// Async-search status/cancel (GET/DELETE /_async_search/<id>) carry no index.
	if path == "/_async_search" || strings.HasPrefix(path, "/_async_search/") {
		return true
	}
	if method != http.MethodPost {
		return false
	}
	return strings.HasSuffix(path, "/_search") ||
		strings.HasSuffix(path, "/_msearch") ||
		strings.HasSuffix(path, "/_async_search")
}

var metadataPrefixes = []string{
	"/_cluster/health",
	"/_cluster/settings",
	"/_nodes",
	"/_mapping",
	"/_field_caps",
	"/_cat",
	"/_xpack",
	"/_license",
	"/_ml",
	"/_stats",
	"/_resolve",
	"/_index_template",
	"/_component_template",
	"/_template",
	"/_data_stream",
	"/_ilm",
	"/_slm",
	"/_snapshot",
	"/_rollup",
	"/_enrich",
	"/_remote",
}

// metadataSuffixes are index-scoped read ops (/<index>/<op>) served by stubs.
var metadataSuffixes = []string{"/_field_caps", "/_stats", "/_mapping"}

// isBareIndexCreate reports a PUT /{index} index-creation request: a single
// path segment that is not a reserved (_-prefixed) or saved-object (.kibana)
// index and carries no op suffix. Those are acknowledged by the metadata route.
func isBareIndexCreate(method, path string) bool {
	if method != http.MethodPut || path == "/" {
		return false
	}
	seg := strings.TrimPrefix(path, "/")
	return !strings.HasPrefix(seg, "_") && !strings.Contains(seg, "/")
}

// indexWriteOp reports a POST /{index}/_update_by_query or /_delete_by_query on
// a non-saved-object index. Saved-object (.kibana) variants route to the store
// first; these are acknowledged as no-ops by the metadata route (VL-backed
// indices are not ES-mutable).
func indexWriteOp(method, path string) (string, bool) {
	if method != http.MethodPost {
		return "", false
	}
	for _, op := range []string{"/_update_by_query", "/_delete_by_query"} {
		if strings.HasSuffix(path, op) {
			return strings.TrimPrefix(op, "/"), true
		}
	}
	return "", false
}

// indexWriteOpAck is the ES-shaped no-op response for an _update_by_query /
// _delete_by_query on a VL-backed (non-mutable) index.
func indexWriteOpAck(op string) map[string]any {
	key := "updated"
	if op == "_delete_by_query" {
		key = "deleted"
	}
	return map[string]any{
		key:                 0,
		"total":             0,
		"batches":           0,
		"version_conflicts": 0,
		"took":              0,
		"failures":          []any{},
	}
}

// isIndexSettingsUpdate reports PUT /{index}/_settings on a non-saved-object
// index, served by the metadata route.
func isIndexSettingsUpdate(method, path string) bool {
	return method == http.MethodPut && strings.HasSuffix(path, "/_settings") && strings.Count(path, "/") == 2
}

func isESQLAutocompleteMetadata(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	if path == "//_alias" {
		return true // The Elasticsearch client sends this for an empty index list.
	}
	path = strings.TrimPrefix(path, "/_all")
	return path == "/_settings/index.hidden,index.mode" || path == "/_settings/index.mode,index.hidden"
}

func isMetadata(path string) bool {
	for _, s := range metadataSuffixes {
		if strings.HasSuffix(path, s) {
			return true
		}
	}
	for _, p := range metadataPrefixes {
		if path == p || strings.HasPrefix(path, p+"/") || strings.HasPrefix(path, p+"?") {
			return true
		}
	}
	return false
}
