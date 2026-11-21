#!/bin/sh
# Smoke-test Kibana startup and adapter search for each version pair. The
# test stack is torn down with its volumes between rows.
#
# Usage:
#   sh scripts/kibana-matrix.sh                 # recommended pair, 8.19.25
#   MATRIX_ROWS="8.17.0=8.17.0" sh scripts/kibana-matrix.sh
#
# Each row is KIBANA_TAG=ES_VERSION. The script exits nonzero on failure.
set -u

COMPOSE="docker/docker-compose.kibana-matrix.yml"
ROWS="${MATRIX_ROWS:-8.19.25=8.19.25}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-300}"

log() { printf '%s\n' "$*"; }

# Poll Kibana's /api/status until overall.level == "available" (or timeout).
wait_boot() {
	tag="$1"
	deadline=$(( $(date +%s) + BOOT_TIMEOUT ))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		level=$(curl -sf "http://127.0.0.1:${MATRIX_KIBANA_PORT:-5601}/api/status" 2>/dev/null \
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
	es_reported=$(curl -sf "http://127.0.0.1:${MATRIX_PROXY_PORT:-9200}/" 2>/dev/null \
		| sed -n 's/.*"number"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)
	search_status=$(curl -sf -o /dev/null -w "%{http_code}" \
		-X POST "http://127.0.0.1:${MATRIX_PROXY_PORT:-9200}/logs*/_search" \
		-H 'Content-Type: application/json' -d '{"size":0,"query":{"match_all":{}}}' 2>/dev/null \
		|| true)
	printf 'reported_es=%s search_http=%s' "$es_reported" "$search_status"
	[ "$es_reported" = "$1" ] && [ "$search_status" = "200" ]
}

run_row() {
	tag="${row%%=*}"
	esv="${row##*=}"
	log "=== kibana:$tag  proxy_es:$esv ==="
	KIBANA_TAG="$tag" ES_VERSION="$esv" docker compose -f "$COMPOSE" up -d --build >/dev/null 2>&1 || { log "  compose up failed"; return 1; }

	result=0
	if wait_boot "$tag"; then
		boot="ok"
		notes="$(smoke "$esv")" || result=1
	else
		boot="FAIL"
		notes="$(docker compose -f "$COMPOSE" logs --tail=3 kibana 2>&1 | tr '\n' ' ')"
		result=1
	fi
	log "| kibana=$tag | proxy_es=$esv | boot=$boot | $notes |"

	docker compose -f "$COMPOSE" down -v >/dev/null 2>&1 || result=1
	return "$result"
}

rc=0
for row in $ROWS; do
	run_row "$row" || rc=1
done
exit "$rc"
