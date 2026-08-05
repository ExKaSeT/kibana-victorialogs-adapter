package metadata

import (
	"net/http"
	"strings"
)

const (
	securityAuthenticateBody  = `{"username":"adapter","roles":["superuser"],"enabled":true,"authentication_realm":{"name":"adapter","type":"adapter"}}`
	securityHasPrivilegesBody = `{"username":"adapter","has_all_requested":true,"cluster":{},"index":{}}`
	securityDefaultBody       = `{}`
)

// SecurityHandler handles Kibana auth probes at /_security/*.
func SecurityHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(securityResponseBody(r.URL.Path)))
}

func securityResponseBody(path string) string {
	switch {
	case strings.HasSuffix(path, "/_authenticate"):
		return securityAuthenticateBody
	case strings.HasSuffix(path, "/_has_privileges"):
		return securityHasPrivilegesBody
	default:
		return securityDefaultBody
	}
}
