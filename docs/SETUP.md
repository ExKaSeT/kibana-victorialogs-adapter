---
title: "Setup — Kibana-VictoriaLogs Adapter"
type: project-doc
status: current
last_checked: 2026-07-28
---

# Setup

End-to-end guide for building, running, testing, and deploying the adapter. The
adapter is a single Go binary — a Kibana / OpenSearch-Dashboards-compatible API
gateway that translates Elasticsearch Query DSL to VictoriaLogs LogsQL and
serves the saved-object / cluster-metadata surface Kibana needs to boot. See
[architecture.md](architecture.md) for the system design and [API.md](API.md)
for the request contract.

## Prerequisites

| Tool | Version | Why |
|---|---|---|
| Go | **1.26+** | Module declares `go 1.26` (raised by the etcd client dep). |
| VictoriaLogs | **v1.52.0+** | The structured-error set is pinned to v1.52.0 (see [RFC.md](RFC.md#spike-findings--victorialogs-v1520-2026-07-23)); newer VL is expected to work and a re-spike unlocks features. |
| Kibana | **8.x** (8.17 verified) | Must share the major and minor ≥ the reported ES minor (see [Kibana Version Support](RFC.md#kibana-version-support)). |
| `golangci-lint` | latest | `make lint`. |
| Docker / Compose | recent | Optional, for the local dev stack and the Kibana matrix harness. |
| `etcd` (optional) | v3.5+ | Only when `PROXY_STORE=etcd` for multi-replica HA. |
| `helm` / `kubectl` (optional) | recent | For Kubernetes deployment. |

No Elasticsearch / OpenSearch is required at any point.

## Version Requirements

- **Go 1.26** — `go.mod` pins it; older toolchains fail to build the etcd client.
- **VictoriaLogs** — LogsQL over `/select/logsql/*`. The structured-error matrix
  in [RFC.md](RFC.md#query-coverage) is verified against **v1.52.0**; a VL
  upgrade should trigger a re-spike of the capability table.
- **Kibana** — pair `PROXY_ES_VERSION` to your Kibana: **share the major** and
  **report a minor ≤ Kibana's minor**. Kibana 8.17 is the verified default;
  other 8.x lines work after aligning `PROXY_ES_VERSION`. Kibana 7.17 is
  unsupported (the Kibana 7.17 saved-object migration is not implemented).

## Build

```bash
make build        # → bin/proxy
go build ./...    # compile-check every package
go vet ./...      # go vet
make lint         # golangci-lint
```

## Configure

Two equivalent paths — env vars always override file values.

**Env vars:** copy `.env.example` → `.env` and edit. The minimum is
`PROXY_VL_URL` (your VictoriaLogs URL). The full table is in
[README.md](../README.md#config) and [AGENTS.md](../AGENTS.md).

**YAML:** set `PROXY_CONFIG=/path/to/config.yaml`. Reference file:
`configs/config.yaml`.

```yaml
backends:
  victorialogs:
    url: "http://victorialogs:9428"
store:
  backend: bolt            # bolt | memory | etcd
  # etcd_endpoints: ["http://etcd:2379"]
search:
  stream_threshold: 1000   # stream _search when size >= this; 0 disables
# tenants:                 # index-pattern → VL tenant (first match wins)
#   - index_pattern: "team1-*"
#     account_id: 1
#     project_id: 0
```

## Run

```bash
go run ./cmd/proxy                       # uses env / defaults
PROXY_CONFIG=./configs/config.yaml \
  ./bin/proxy                            # binary + YAML config
```

The proxy listens on `0.0.0.0:9200` by default (ES port) so a Kibana pointed at
`http://adapter:9200` behaves as if it were Elasticsearch.

Point Kibana at the adapter by setting `elasticsearch.hosts` to the adapter URL
in `kibana.yml`. A fresh Kibana 8.17 boots standalone and reaches
`overall: available` (196/196 plugins); Discover renders VictoriaLogs documents.

## Test

```bash
make test                # unit tests
go test -race ./...      # unit tests with the race detector (pre-commit gate)
make test-integration    # + integration (build tag `integration`; needs VL + etcd)
make openapi-lint        # redocly lint of docs/openapi.yaml
```

Pre-commit gate (all must pass):

```bash
gofmt -w ./... && golangci-lint run && go vet ./... && go test ./... -cover -race
```

The integration suite boots VictoriaLogs (+ etcd) via
`docker/docker-compose.test.yml` and exercises the translator, aggregations,
streaming, and the etcd engine against live backends.

## Local Dev Stack

```bash
make docker-up           # VictoriaLogs + log generator + (optional) Kibana
make docker-down
```

`docker/docker-compose.yml` brings up VictoriaLogs with bounded retention and a
log generator; `docker/docker-compose.kibana-matrix.yml` + `scripts/kibana-matrix.sh`
boot each Kibana tag against the proxy and smoke-test boot, data-view creation,
a Discover-style search, and dashboard save.

## Deploy

### Docker

`docker/Dockerfile` builds a static binary on `golang:1.26` and ships it on a
minimal runtime image. `docker/Dockerfile.test` is the CI image.

### Kubernetes (raw manifests)

```bash
kubectl apply -f deploy/kubernetes/    # namespace, configmap, deployment, service
```

### Helm

```bash
helm install kibana-adapter deploy/helm/ \
  --set config.vlURL=http://victorialogs:9428 \
  --set config.boltPath=/data/savedobjects.db \
  --set config.esVersion=8.17.0
```

For HA, set `replicaCount > 1`, `config.storeBackend=etcd`, and
`config.etcdEndpoints`. Persistent volume holds the BoltDB file when
`persistence.enabled=true`. A Prometheus `ServiceMonitor` is optional.

### TLS / Ingress

TLS is terminated at the ingress / load balancer today; the adapter itself
speaks plain HTTP. mTLS termination in the adapter is on the backlog.

## Operations

| Action | How |
|---|---|
| Health (liveness) | `GET /health` |
| Health (readiness, probes VL) | `GET /health/ready` |
| Metrics (Prometheus) | `GET /metrics` |
| Saved-object backup (consistent BoltDB snapshot) | `curl -o backup.db http://adapter:9200/_savedobjects/backup` (501 on non-bolt engines — use `etcdctl snapshot save` for etcd) |
| OpenAPI spec | `GET /openapi.yaml` |
| Tracing | Set `PROXY_OTLP_ENDPOINT` to an OTel collector OTLP/gRPC endpoint |

## Troubleshooting

| Symptom | Fix |
|---|---|
| Kibana refuses to connect / loops on setup | Version mismatch — align `PROXY_ES_VERSION` to Kibana (share major, ≤ minor). |
| Kibana stuck on "Elasticsearch product check" | Confirm the adapter (not real ES) is reachable; the `X-Elastic-Product: Elasticsearch` header is set by the `proxy.ElasticProduct` middleware. |
| Saved-object writes conflict under HA | BoltDB is single-writer — switch to `PROXY_STORE=etcd` for `replicas > 1`. |
| `unsupported_feature` 400s | Expected — the translator refuses features with no LogsQL equivalent; see [RFC.md](RFC.md#query-coverage). |

## References

- [architecture.md](architecture.md) — system design, data flows, scalability.
- [API.md](API.md) — request contract and error model.
- [RFC.md](RFC.md) — query/agg coverage matrix, Kibana version support, NFRs.
- [roadmap.md](roadmap.md) — features and backlog.
