#!/bin/sh
# vlprobe.sh — probe VictoriaLogs for LogsQL capabilities the proxy relies on.
# Usage: VL_URL=http://localhost:9428 sh scripts/vlprobe.sh
set -u
VL="${VL_URL:-http://localhost:9428}"

probe() {
	name="$1"; query="$2"
	out=$(curl -sG "$VL/select/logsql/query" --data-urlencode "query=$query" | head -c 300)
	printf '%-28s %s\n' "$name" "${out:-<empty>}"
}

# seed one log line so stats functions have input
curl -s -X POST "$VL/insert/jsonline" \
	-H 'Content-Type: application/stream+json' \
	-d '{"_msg":"hello world","level":"info","rows":"42","ip":"192.0.2.5","_time":"2026-01-01T00:00:00Z"}' >/dev/null

probe "count_if" '* | stats count_if(level:info) as c'
probe "count_if_time" '* | stats count_if(_time:>=2025-01-01T00:00:00Z) as c'
probe "avg_if" '* | stats avg_if(rows, level:info) as c'
probe "sum_if" '* | stats sum_if(rows, level:info) as c'
probe "min_if_max_if" '* | stats min_if(rows, level:info) as lo, max_if(rows, level:info) as hi'
probe "sort_asc_limit" '* | stats count() as c by (level) | sort by (c) limit 1'
probe "in_filter" 'level:in("info","error")'
probe "ipv4_range" 'ip:ipv4_range("192.0.2.1","192.0.2.9")'
probe "any_value" '* | stats any_value(level) as v'
probe "first_value" '* | stats first_value(level) as v'
probe "stddev_stdvar" '* | stats stddev(rows) as sd, stdvar(rows) as sv'
curl -s "$VL/health"; echo
curl -s "$VL/status" | head -c 300; echo
