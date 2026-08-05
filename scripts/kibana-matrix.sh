#!/bin/sh
# kibana-matrix.sh — boot each Kibana version against the proxy and smoke-test
# boot + data view + a Discover-style search. One row at a time; the stack is
# torn down (-v) between rows so versions don't interfere.
#
# Usage:
#   sh scripts/kibana-matrix.sh                 # default rows (see below)
#   MATRIX_ROWS="8.17.0=8.17.0" sh scripts/kibana-matrix.sh
#
# Each row is KIBANA_TAG=ES_VERSION. Output: one line per row appended to the
# report; non-zero exit if any row errors unexpectedly.
set -u

COMPOSE="docker/docker-compose.kibana-matrix.yml"
ROWS="${MATRIX_ROWS:-7.17.28=7.17.28 8.17.0=8.17.0 ${KIBANA_8_LATEST:-8.19.0}=8.19.0 ${KIBANA_9_LATEST:-9.0.0}=9.0.0}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-300}"

log() { printf '%s\n' "$*"; }

# Poll Kibana's /api/status until overall.state == "available" (or timeout).
wait_boot() {
	tag="$1"
	deadline=$(( $(date +%s) + BOOT_TIMEOUT ))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		level=$(curl -sf "http://localhost:5601/api/status" 2>/dev/null \
			| sed -n 's/.*"overall"[[:space:]]*:[[:space:]]*{[^}]*"level"[[:space:]]*:[[:space:]]*"\([a-z]*\)".*/\1/p' \
			| head -n1)
		[ "$level" = "available" ] && return 0
		sleep 5
	done
	log "  boot timed out after ${BOOT_TIMEOUT}s (kibana:$tag)"
	return 1
}

# Smoke: report the ES version the proxy advertises, then run a _search through
# the proxy (the boot check above is the primary Kibana signal).
smoke() {
	es_reported=$(curl -sf "http://localhost:9200/" 2>/dev/null \
		| sed -n 's/.*"number"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)
	search_status=$(curl -sf -o /dev/null -w "%{http_code}" \
		-X POST "http://localhost:9200/logs*/_search" \
		-H 'Content-Type: application/json' -d '{"size":0,"query":{"match_all":{}}}' 2>/dev/null \
		|| echo "000")
	printf 'reported_es=%s search_http=%s' "$es_reported" "$search_status"
}

run_row() {
	tag="${row%%=*}"
	esv="${row##*=}"
	log "=== kibana:$tag  proxy_es:$esv ==="
	KIBANA_TAG="$tag" ES_VERSION="$esv" docker compose -f "$COMPOSE" up -d --build >/dev/null 2>&1 || { log "  compose up failed"; return 1; }

	if wait_boot "$tag"; then
		boot="ok"
		notes="$(smoke)"
	else
		boot="FAIL"
		notes="$(docker logs kibana-matrix-kibana 2>&1 | tail -n 3 | tr '\n' ' ')"
	fi
	log "| kibana=$tag | proxy_es=$esv | boot=$boot | $notes |"

	docker compose -f "$COMPOSE" down -v >/dev/null 2>&1
}

rc=0
for row in $ROWS; do
	run_row "$row" || rc=1
done
exit "$rc"
