#!/usr/bin/env bash
# Seed VictoriaLogs with realistic Istio access logs and application logs so the
# adapter (and Kibana, once migrated) has meaningful data to query.
#
# Usage:
#   scripts/seed-victorialogs.sh [VL_URL] [COUNT]
#   VL_URL  VictoriaLogs base URL (default http://localhost:9428)
#   COUNT   approximate logs per category (default 60)
#
# Streams are keyed by (log_type, namespace, service). Fields are flat so the
# adapter's ES DSL -> LogsQL translation (term/range/bool/wildcard) maps cleanly.
set -euo pipefail

VL_URL="${1:-http://localhost:9428}"
COUNT="${2:-60}"

# Portable epoch -> RFC3339 (UTC).
rfc3339() {
  if date --version >/dev/null 2>&1; then
    date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ      # GNU
  else
    date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ        # BSD/macOS
  fi
}

now=$(date -u +%s)
payload="$(mktemp)"
trap 'rm -f "$payload"' EXIT

# --- Istio / Envoy proxy access logs ---------------------------------------
istio_services=(productpage reviews ratings details checkout)
istio_paths=("/productpage" "/api/v1/products" "/api/v1/reviews" "/health" "/metrics")
istio_methods=(GET GET GET POST PUT)
istio_codes=(200 200 200 201 304 404 429 500 503)
for ((i = 0; i < COUNT; i++)); do
  svc=${istio_services[$((i % ${#istio_services[@]}))]}
  path=${istio_paths[$((i % ${#istio_paths[@]}))]}
  method=${istio_methods[$((i % ${#istio_methods[@]}))]}
  code=${istio_codes[$((i % ${#istio_codes[@]}))]}
  dur=$(( (i * 13 % 480) + 5 ))
  ts=$(rfc3339 $((now - i * 7)))
  printf '{"_time":"%s","_msg":"%s %s %s","log_type":"istio","namespace":"mesh","service":"%s","method":"%s","path":"%s","protocol":"HTTP/1.1","response_code":%s,"response_flags":"-","bytes_sent":%d,"duration_ms":%d,"upstream_service_time_ms":%d,"source_workload":"istio-ingressgateway","destination_workload":"%s","authority":"%s:9080","connection_security_policy":"mutual_tls"}\n' \
    "$ts" "$method" "$path" "$code" "$svc" "$method" "$path" "$code" $(( (i * 91 % 9000) + 100 )) "$dur" $(( dur > 3 ? dur - 3 : 1 )) "$svc" "$svc" >>"$payload"
done

# --- Application logs -------------------------------------------------------
app_services=(checkout payment inventory auth gateway)
app_levels=(info info info warn error debug)
app_msgs=("request handled" "cache miss, fetching" "slow downstream call" "retry scheduled" "payment gateway timeout" "trace sampled")
app_errtypes=("" "" "" "" "TimeoutException" "")
for ((i = 0; i < COUNT; i++)); do
  svc=${app_services[$((i % ${#app_services[@]}))]}
  level=${app_levels[$((i % ${#app_levels[@]}))]}
  msg=${app_msgs[$((i % ${#app_msgs[@]}))]}
  errt=${app_errtypes[$((i % ${#app_errtypes[@]}))]}
  ts=$(rfc3339 $((now - i * 5)))
  if [[ -n "$errt" ]]; then
    printf '{"_time":"%s","_msg":"%s","log_type":"application","namespace":"shop","service":"%s","level":"%s","logger":"example.shop.%s","thread":"http-nio-exec-%d","trace_id":"%08x","latency_ms":%d,"error_type":"%s"}\n' \
      "$ts" "$msg" "$svc" "$level" "$svc" $((i % 16)) $((i * 2654435761 & 0xffffffff)) $(( (i * 17 % 1200) + 50 )) "$errt" >>"$payload"
  else
    printf '{"_time":"%s","_msg":"%s","log_type":"application","namespace":"shop","service":"%s","level":"%s","logger":"example.shop.%s","thread":"http-nio-exec-%d","trace_id":"%08x","latency_ms":%d}\n' \
      "$ts" "$msg" "$svc" "$level" "$svc" $((i % 16)) $((i * 2654435761 & 0xffffffff)) $(( (i * 17 % 1200) + 50 )) >>"$payload"
  fi
done

total=$(wc -l <"$payload" | tr -d ' ')
echo "Ingesting ${total} logs into ${VL_URL} ..."
curl -sf -X POST "${VL_URL}/insert/jsonline?_stream_fields=log_type,namespace,service" \
  -H 'Content-Type: application/stream+json' --data-binary "@${payload}" \
  -w 'insert -> HTTP %{http_code}\n'

# VictoriaLogs flushes asynchronously; give it a moment before querying.
sleep 1
echo "Done. Try: curl -s '${VL_URL}/select/logsql/query' --data-urlencode 'query=log_type:istio response_code:>=500' | head"
