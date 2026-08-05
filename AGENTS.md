# AGENTS.md

Canonical source of truth for all agents (Claude Code, Copilot, Codex) in this repo. Read fully before any task. See [docs/architecture.md](docs/architecture.md) for full system design.

## Project

API gateway that lets Kibana / OpenSearch-Dashboards use VictoriaLogs as the log backend. Saved objects live behind a pluggable storage engine — embedded BoltDB by default, `memory`, or `etcd` for multi-replica HA (no Elasticsearch). Log queries are translated ES Query DSL → LogsQL on the fly (with per-index-pattern VL tenant routing), and ES cluster metadata is stubbed in-process so Kibana boots. Optional per-client-IP rate limiting fronts every route.

## Commands

```bash
make build              # → bin/proxy
go run ./cmd/proxy      # run
make test               # unit tests
make test-integration   # + integration (build tag `integration`)
go test ./internal/query/ -run TestTranslate   # single package/test
make lint               # golangci-lint        make fmt   # gofmt + goimports        make vet
```

Pre-commit gate (all must pass):

```bash
gofmt -w ./... && golangci-lint run && go vet ./... && go test ./... -cover -race
```

### Config

Loaded via `config.LoadAuto()`: from a YAML file when `PROXY_CONFIG` is set (overlaid on defaults), else from env + defaults. Env vars always override file values.

| Variable | Default | Purpose |
|---|---|---|
| `PROXY_CONFIG` | _(unset)_ | Path to YAML config file (optional) |
| `PROXY_VL_URL` | `http://localhost:9428` | VictoriaLogs backend |
| `PROXY_ES_VERSION` | `8.17.0` | Reported Elasticsearch version (semver X.Y.Z); Kibana matches it against its own — share the major, report a minor ≤ Kibana's. See [docs/RFC.md](docs/RFC.md) |
| `PROXY_BOLT_PATH` | `./var/savedobjects.db` | BoltDB file for saved objects |
| `PROXY_SCROLL_TTL` | `1m` | Scroll context TTL |
| `PROXY_LISTEN_ADDR` | `0.0.0.0` | Bind address |
| `PROXY_PORT` | `9200` | Listen port |
| `PROXY_LOG_LEVEL` | `info` | `debug`/`info`/`warn`/`error` |
| `PROXY_LOG_FORMAT` | `json` | `json` or `text` |
| `PROXY_FIELD_CACHE_TTL` | `60s` | VL field metadata cache TTL |
| `PROXY_FIELD_CACHE_MAX` | `1000` | Max field cache entries |
| `PROXY_OTLP_ENDPOINT` | _(unset)_ | OTel collector gRPC endpoint (no-op if unset) |
| `PROXY_SERVICE_NAME` | `kibana-victorialogs-adapter` | OTel service name |
| `PROXY_STREAM_THRESHOLD` | `1000` | Stream `_search` when `size` ≥ this; 0 disables |
| `PROXY_RATE_LIMIT_RPS` | `0` | Per-client-IP token bucket; 0 disables |
| `PROXY_RATE_LIMIT_BURST` | `0` | Burst; defaults to 2×rps |
| `PROXY_STORE` | `bolt` | Saved-object engine: `bolt` \| `memory` \| `etcd` |
| `PROXY_ETCD_ENDPOINTS` | _(unset)_ | Comma list; required for `etcd` |
| `PROXY_ETCD_DIAL_TIMEOUT` | `5s` | etcd dial timeout |
| `PROXY_TENANTS` | _(unset)_ | `pattern=acct:proj,...` index→VL tenant rules |

## Architecture

### Request routing

`PathClassifier` maps each request to one of five routes:

| Route | Trigger | Backend |
|---|---|---|
| `RouteSavedObject` | `/.kibana*`, `/api/saved_objects/*`, and SO/migration ops `/_alias*`, `/_pit`, `/_reindex`, `/_tasks*`, `/_mget`, root `POST /_search` (pit), root `/_bulk` | BoltDB store (incl. migration v2 + SO client APIs) |
| `RouteSecurity` | `/_security/*` | `metadata.SecurityHandler` stub |
| `RouteLogQuery` | `POST <index>/_search`, `*/_msearch`, `*/_async_search`, `*/_search/scroll`; `GET/DELETE /_async_search/*` (root `/_search` is a saved-object pit search) | VictoriaLogs (translated) |
| `RouteMetadata` | `/` (ES root info), `/_cluster/*`, `/_nodes`, `/_xpack`, `/_license`, `/_ml`, `/_cat`, `/_resolve`, `/_stats`, `/_index_template`, `/_component_template`, `/_data_stream`, `/_ilm`, `/_slm`, `/_snapshot`, `/_rollup`, `/_enrich`, `/_remote`, and index-scoped suffixes `*/_field_caps`, `*/_stats`, `*/_mapping` | In-process stubs |
| `RouteDefault` | everything else | 404 JSON |

Every response carries `X-Elastic-Product: Elasticsearch` (`proxy.ElasticProduct` middleware) and the root/nodes stubs report ES `8.17.0` — both required for Kibana 8.x's product + version checks. A fresh Kibana 8.17 boots fully standalone (saved-object migration v2 runs over the store; no Elasticsearch) and reaches `overall: available` (196/196 plugins) — taskManager runs against the saved-object aggregation engine; Discover renders VictoriaLogs documents and data views/Stack Management work. SO search honors `rest_total_hits_as_int`, array-aware `term` (namespace filters), and returns `_seq_no`/`_primary_term`/`sort`. `_field_caps` exposes VL fields (via `/select/logsql/field_names`) with `_time`→`@timestamp` (date).

Outside the classifier, `main.go` registers `/health`, `/health/ready`, `/metrics`, and `GET /_savedobjects/backup` (consistent snapshot; 501 on non-bolt engines) directly on the chi router; the per-IP rate limiter middleware (when `PROXY_RATE_LIMIT_RPS > 0`) exempts health/metrics. Log queries resolve a VL tenant from the request's index (`internal/tenant`, first glob match wins) and `VLBackend` sets `AccountID`/`ProjectID` headers. Plain `_search` (no scroll/aggs) with `size >= stream threshold` streams hits to the wire (`response.StreamSearch`).

### Packages

| Package | Purpose |
|---|---|
| `internal/proxy` | Stateless orchestrator: chi router, middleware, classifier, health, per-IP rate limiter. Split across `proxy.go` (core/dispatch), `logquery.go` (search/msearch/async/scroll + streaming + agg plan execution), `ratelimit.go`, `ndjson.go`, `httpwrite.go`, `metrics.go`. Depends on VictoriaLogs via the `LogQuerier` interface |
| `internal/query` | ES DSL → LogsQL translation (Translator + Handler registry) and the aggregation planner (`BuildAggPlan`: one VL stats query per bucket node, metric columns `__m<i>`) |
| `internal/response` | VL NDJSON → ES `_search` formatting (buffered `Format` + `StreamSearch`), agg-tree assembly (`FormatAggsMulti`), scroll store |
| `internal/savedobjects` | Saved-object store over an `Engine` seam (`engine.go`; `engine_bolt.go`, `engine_memory.go`, `engine_etcd.go`): CRUD, bulk (incl. `update`), `_mget`, search (multi-index, `search_after`, `rest_total_hits_as_int`), aliases, index admin, Kibana migration-v2 ops, backup (`backup.go`), and an ES **aggregation engine** for SO search. Split: `handler.go`, `crud.go`, `bulk.go`, `search.go`, `msearch.go`, `index.go`, `indexmeta.go`, `migration.go`, `aggs.go` |
| `internal/backend` | `VLBackend` HTTP client for VictoriaLogs (sets tenant headers from ctx) |
| `internal/tenant` | Index-pattern → VL tenant resolver + context carrier |
| `internal/metadata` | ES metadata stubs (Registry) + security stub |
| `internal/telemetry` | OTel OTLP/gRPC tracer setup |
| `internal/config` | `Load`/`LoadFromFile`/`LoadAuto` (env + YAML) |
| `internal/metrics` | Prometheus metrics |
| `internal/cache` | TTL field cache for VL stream metadata |

### Translation pipeline

ES Query DSL → LogsQL in three steps: **Parse** (`query/parser.go`: JSON → AST) → **Translate** (`query/registry.go`: walk AST via `Handler` registry) → **Format** (`response/formatter.go`: VL NDJSON → ES JSON). To add a query type, implement `Handler` and register it in `query.New()`. Translated query types: `match_all`, `match_none` (short-circuits to empty), `term`, `terms`, `range`, `bool`, `query_string`, `wildcard`, `exists`, `prefix`, `regexp`, `fuzzy`, the full-text family (`match`, `match_phrase`, `match_phrase_prefix`, `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string`), and the wrappers (`constant_score`, `function_score`, `boosting`, `dis_max`). Unsupported query types → `UnsupportedFeatureError{Kind: KindQuery}`. `bool` handles `must`/`filter` (both conjunctive — Kibana Discover puts everything in `filter`), `should`, `must_not`; an empty bool/query → `*`. `_time`/`@timestamp` ranges are extracted to VL `start`/`end` with ES date-math (`now-15m`, `now-7d`, `now-1M`). `_msearch` bodies are NDJSON header/body pairs; each pair reuses the full `_search` execution path (agg attachment + typed per-entry errors) and the response is a single `application/json` object `{"responses":[...]}` (one entry per pair) — not NDJSON. ES|QL (`POST /_query`, `/_query/async`) is a separate piped query language; a **minimal subset (`FROM \| LIMIT` + the `filter` time window) translates to VictoriaLogs** (`internal/proxy/esql.go`), while richer clauses (`WHERE`/`STATS`/`EVAL`/`SORT`/functions) are rejected with a typed `unsupported_feature`; see the Kibana compatibility matrix in [docs/RFC.md](docs/RFC.md#kibana-feature-compatibility) and the backlog in [docs/roadmap.md](docs/roadmap.md).

Aggregations: `query.BuildAggPlan(base, AggPlanOpts{Tr, Start, End}, specs)` emits one VL `stats` query per bucket node, with metric children as positional `__m<i>` columns. Bucket kinds: `terms`, `date_histogram`, `histogram`, `auto_date_histogram`, `multi_terms`, `composite` (+`after` cursor), `global`, and the conditional family (`filter`, `filters`, `range`, `date_range`, `ip_range`, `adjacency_matrix`, `missing`, `rare_terms`) which fan out to one query per bucket via the `Translator`. Metric kinds: `avg`/`sum`/`min`/`max`/`stats`/`extended_stats`/`cardinality`/`value_count`/`percentiles`. Pipeline aggs (`derivative`, `cumulative_sum`, `moving_avg`, `serial_diff`, `*_bucket` reductions) are computed in-proxy by `response.applyPipelineAggs` after the tree is built. Unsupported aggs → `UnsupportedFeatureError{Kind: KindAggregation}` (or `KindPipelineAgg`); the plan is validated before any VL fetch so an unsupported agg fails the whole request with no partial results. See [docs/RFC.md](docs/RFC.md) for the full matrix.

### Observability

Prometheus metrics at `/metrics`: `active_connections`, `requests_total`, `backend_requests_total`, `backend_errors_total`, `request_duration_seconds`, `translation_duration_seconds`, `translation_errors_total`, `rate_limited_total`. Health: `/health` (liveness), `/health/ready` (readiness, checks VL). OTel OTLP/gRPC tracing when `PROXY_OTLP_ENDPOINT` is set. Structured slog with request IDs; never log secrets/PII.

## Engineering Standards

**Code:** MVP → incremental → TDD (failing test first). Return early; small functions (<50 LOC) and files (<300 LOC); flat structure, avoid inheritance; no circular deps; no duplication (merge if mergeable); consistent naming. Self-documenting code — comment only non-obvious logic; no commented-out code, no double blank lines, no emojis. Refactors extract but never change logic.

**Testing:** Structure each as happy path / edge / error / idempotency. Coverage: business logic 70%+, critical paths 90%+. Keep the suite under 300 cases; delete obsolete tests with the code they covered.

**Security:** Never commit secrets — use env vars. Never trust input: validate at boundaries, parameterized queries, sanitize output, validate uploads. Strong password hashing; short-lived JWTs with rotation; HTTPS/mTLS; rate limiting + retry/back-off. Audit deps; no deprecated/beta/>2yr-old libraries.

**Dependencies:** Stable, maintained, current only.

**Files:** Avoid destructive ops (`rm -rf` → `trash`); no `sudo` (ask the user to run it separately). Docs live in `/docs`, never the root. Record change summaries in `.claude/CHANGELOG.md`. Prefer the Read tool over `cat`/`head`/`tail` for files (never echo sensitive files).

## Git & Commits

**NEVER run git write operations without explicit user instruction.** Read-only (`status`, `diff`, `log`, `show`, `branch -l`) is fine; `add`/`commit`/`push`/`pull`/`merge`/`rebase`/`checkout`/`branch` require the user to ask. When work is done, report it ready and let the user commit.

Commits: small, atomic, sequential — no skipped phases. Tests/lint/build/docs must pass first. Don't commit docs or plans. No backward-compat shims — delete old code. Never add a `Co-authored-by` line. Format:

```
[component] action: description
- Why change 1
- Closes #123
```

## Workflow

Plan non-trivial work before touching code. Use sub-agents for parallel research to keep context clean. Find root causes — no temp fixes or hacks. Minimize blast radius. Verify before claiming done ("is there a more elegant solution?"). Be concise in reports; don't validate correctness with praise ("you're right", "great question").

## Self-Maintenance

After any structural change (new package/route/file split, dep change, test-count shift), update this file: package tables, commands, env vars, and any new gotcha. Keep it the single source of truth.
