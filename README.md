# Kibana-VictoriaLogs Adapter

A single-binary Go API gateway that lets **Kibana / OpenSearch Dashboards** use
**VictoriaLogs** as the log backend — **no Elasticsearch required**. ES Query DSL
is translated to LogsQL on the fly, saved objects live in an embedded store
(BoltDB / memory / etcd), and the ES cluster / security surface is stubbed
in-process so a stock Kibana boots standalone.

**v0.1.0** — initial release. Full-text query family (`match` / `multi_match` /
`simple_query_string` / ...), conditional + pipeline aggregations (Lens), a
configurable reported ES version (`PROXY_ES_VERSION`), a served OpenAPI spec
(`GET /openapi.yaml`), and structured `unsupported_feature` errors for every
untranslatable feature. See [docs/RFC.md](docs/RFC.md) for the query/agg
coverage matrix and [docs/roadmap.md](docs/roadmap.md) for the feature list and
roadmap.

## Quick Start

```bash
git clone https://github.com/ekarisky/kibana-victorialogs-adapter.git
cd kibana-victorialogs-adapter
cp .env.example .env
# Edit .env — set PROXY_VL_URL to your VictoriaLogs instance
go run ./cmd/proxy
```

Point Kibana at the adapter by setting `elasticsearch.hosts` to
`http://adapter:9200` in `kibana.yml`. A fresh Kibana 8.17 boots standalone and
reaches `overall: available` (196/196 plugins); Discover renders VictoriaLogs
documents.

See [docs/SETUP.md](docs/SETUP.md) for the full prereq / build / run / test /
deploy guide.

## Config

Set `PROXY_CONFIG=/path/to/config.yaml` to load a YAML config file
(`configs/config.yaml` for reference). Without it, env vars are used. Env vars
always override file values.

| Variable | Default | Purpose |
|---|---|---|
| `PROXY_VL_URL` | `http://localhost:9428` | VictoriaLogs (log queries) |
| `PROXY_BOLT_PATH` | `./var/savedobjects.db` | BoltDB file for saved objects |
| `PROXY_SCROLL_TTL` | `1m` | Scroll context TTL |
| `PROXY_LISTEN_ADDR` | `0.0.0.0` | Bind address |
| `PROXY_PORT` | `9200` | Listen port |
| `PROXY_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `PROXY_LOG_FORMAT` | `json` | `json` or `text` |
| `PROXY_OTLP_ENDPOINT` | _(unset)_ | OTel collector endpoint (optional) |
| `PROXY_STREAM_THRESHOLD` | `1000` | Stream `_search` when `size` ≥ this (0 disables) |
| `PROXY_RATE_LIMIT_RPS` | `0` | Per-client-IP rate limit (0 disables) |
| `PROXY_ES_VERSION` | `8.17.0` | Reported ES version — pair with Kibana (share major, ≤ minor) |
| `PROXY_STORE` | `bolt` | Saved-object backend: `bolt`, `memory`, `etcd` (HA) |
| `PROXY_ETCD_ENDPOINTS` | _(unset)_ | etcd endpoints for `PROXY_STORE=etcd` |
| `PROXY_TENANTS` | _(unset)_ | Index-pattern → VL tenant rules (`team1-*=1:0,...`) |

The full table (including `PROXY_CONFIG`, `PROXY_FIELD_CACHE_*`,
`PROXY_RATE_LIMIT_BURST`, `PROXY_ETCD_DIAL_TIMEOUT`) is in
[AGENTS.md](AGENTS.md).

Zero-downtime saved-object backup: `curl -o backup.db http://localhost:9200/_savedobjects/backup`

## Build & Test

```bash
make build         # → bin/proxy
make test          # unit tests
go test -race ./...# pre-commit gate
make lint          # golangci-lint
make openapi-lint  # redocly lint of docs/openapi.yaml
```

## Deploy

```bash
# Docker
docker build -f docker/Dockerfile -t kibana-victorialogs-adapter .

# Kubernetes
kubectl apply -f deploy/kubernetes/

# Helm
helm install kibana-adapter deploy/helm/ \
  --set config.vlURL=http://my-vl:9428 \
  --set config.boltPath=/data/savedobjects.db \
  --set config.esVersion=8.17.0
```

For HA, set `replicaCount > 1`, `config.storeBackend=etcd`, and
`config.etcdEndpoints`. See [docs/SETUP.md](docs/SETUP.md#deploy) for details.

## Documentation

- [Architecture](docs/architecture.md) — system design, data flows, scalability.
- [Setup](docs/SETUP.md) — prereqs, build, run, test, deploy.
- [API reference](docs/API.md) — translated surface, error model, ES version pairing.
- [RFC](docs/RFC.md) — query/agg coverage matrix, Kibana version support, NFRs.
- [Roadmap](docs/roadmap.md) — features and backlog.
- [OpenAPI spec](docs/openapi.yaml) — served at `GET /openapi.yaml`.
- [Security](SECURITY.md) — reporting vulnerabilities, threat model.
- [Contributing](CONTRIBUTING.md) — branches, commits, test gate.
