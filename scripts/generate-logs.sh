#!/bin/sh
# Continuously ingest small batches of Istio access logs and application logs
# into VictoriaLogs. Intended for demo/dev stacks; pair it with VictoriaLogs'
# low retention (see docker-compose.yml) so disk usage stays bounded.
#
# Env:
#   VL_URL    VictoriaLogs base URL (default http://localhost:9428)
#   INTERVAL  seconds between batches (default 5)
#   BATCH     logs per batch (default 20)
#
# POSIX sh: runs in alpine / curlimages/curl as well as a normal shell.
set -eu

VL_URL="${VL_URL:-http://localhost:9428}"
INTERVAL="${INTERVAL:-5}"
BATCH="${BATCH:-20}"

# nth INDEX word1 word2 ...  -> prints the (INDEX mod count)-th word (1-based).
nth() {
	idx=$1
	shift
	count=$#
	idx=$((idx % count + 1))
	eval "printf '%s' \"\${$idx}\""
}

post() { # POST ndjson on stdin to VictoriaLogs (curl or busybox wget)
	if command -v curl >/dev/null 2>&1; then
		curl -sf -X POST "${VL_URL}/insert/jsonline?_stream_fields=log_type,namespace,service" \
			-H 'Content-Type: application/stream+json' --data-binary @- >/dev/null
	else
		wget -q -O - --header='Content-Type: application/stream+json' \
			--post-file=- "${VL_URL}/insert/jsonline?_stream_fields=log_type,namespace,service" >/dev/null
	fi
}

methods="GET GET GET POST PUT"
paths="/api/v1/products /api/v1/orders /productpage /health /metrics"
codes="200 200 200 201 404 429 500 503"
istio_svcs="productpage reviews ratings checkout payment"
levels="info info info warn error debug"
app_svcs="checkout payment inventory auth gateway"

echo "generate-logs: VL=${VL_URL} interval=${INTERVAL}s batch=${BATCH}/cycle"
c=0
while :; do
	{
		j=0
		while [ "$j" -lt "$BATCH" ]; do
			k=$((c + j))
			ts=$(date -u +%Y-%m-%dT%H:%M:%SZ)
			if [ $((k % 2)) -eq 0 ]; then
				m=$(nth "$k" $methods)
				p=$(nth "$k" $paths)
				code=$(nth "$k" $codes)
				svc=$(nth "$k" $istio_svcs)
				printf '{"_time":"%s","_msg":"%s %s %s","log_type":"istio","namespace":"mesh","service":"%s","method":"%s","path":"%s","protocol":"HTTP/1.1","response_code":%s,"response_flags":"-","duration_ms":%s,"source_workload":"istio-ingressgateway","destination_workload":"%s"}\n' \
					"$ts" "$m" "$p" "$code" "$svc" "$m" "$p" "$code" "$((k % 500 + 5))" "$svc"
			else
				lvl=$(nth "$k" $levels)
				svc=$(nth "$k" $app_svcs)
				printf '{"_time":"%s","_msg":"application event %s","log_type":"application","namespace":"shop","service":"%s","level":"%s","logger":"com.shop.%s","latency_ms":%s}\n' \
					"$ts" "$lvl" "$svc" "$lvl" "$svc" "$((k % 800 + 10))"
			fi
			j=$((j + 1))
		done
	} | post || echo "generate-logs: batch failed (VL not ready?), retrying"
	c=$((c + BATCH))
	sleep "$INTERVAL"
done
