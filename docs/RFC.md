---
title: "RFC — Kibana-VictoriaLogs Adapter"
type: project-doc
status: current
last_checked: 2026-07-31
---

# RFC — Kibana-VictoriaLogs Adapter

> This is the canonical home for two matrices referenced across the repo: **Query Coverage** and **Kibana Version Support** (see [README](../README.md) and [AGENTS.md](../AGENTS.md)). The design detail behind these tables lives in the archived plans under `docs/plans/archive/`.

## Context & Problem

Teams standardized on the Kibana / OpenSearch Dashboards UI want to stop running Elasticsearch / OpenSearch for logs and store them in VictoriaLogs instead — for cost, operational simplicity, and consolidation on the VictoriaMetrics stack. Neither Kibana nor OpenSearch Dashboards can talk to VictoriaLogs directly: VictoriaLogs speaks LogsQL over `/select/logsql/*`, while these UIs issue Elasticsearch / OpenSearch Query DSL against `/_search`, `/_msearch`, `/_field_caps`, `/_mapping`, and a large surface of cluster/security/saved-object APIs. The adapter is the translation layer plus the missing non-query API surface that lets a stock Kibana boot and treat VictoriaLogs as its log backend.

## Decisions

- Go gateway translating the Kibana / OpenSearch-Dashboards (ES / OpenSearch) API to VictoriaLogs.
- Saved objects in pluggable backends: BoltDB (`bolt`), in-memory (`memory`), or etcd (`etcd`) for multi-replica HA.
- Per-index-pattern VictoriaLogs tenant routing (`PROXY_TENANTS`).
- Streaming `_search` beyond a threshold (`PROXY_STREAM_THRESHOLD`); full-text + conditional / pipeline aggregations.
- Zero-downtime backup via `GET /_savedobjects/backup`.
- Per-client-IP rate limiting; configurable reported ES version (`PROXY_ES_VERSION`) to pair with Kibana.
- Served OpenAPI spec (`GET /openapi.yaml`); structured `unsupported_feature` errors.

## Alternatives Considered

| Alternative | Outcome |
|---|---|
| **Custom Kibana data plugin** | Rejected. Kibana's data layer is deeply coupled to the ES APIs (query, fields, saved objects, telemetry); a plugin still needs a backend that speaks ES, and would re-couple us to Kibana's plugin platform and release cadence. A network-level proxy keeps the UI unmodified and backend-swappable. |
| **Grafana + VictoriaLogs datasource** | Viable alternative UI, not a substitute. Teams with existing Kibana dashboards, saved searches, and operator muscle memory would have to migrate. We serve the Kibana audience directly; Grafana remains a complementary option. |
| **VictoriaLogs built-in web UI** | Already exists and is useful for ad-hoc LogsQL, but lacks Kibana's saved-object / dashboard / Lens ecosystem. Out of scope to replace. |
| **Native ES-compat API in VictoriaLogs** | VictoriaLogs exposes LogsQL only; there is no ES-Query-DSL-compatibility layer for logs. A translation proxy is therefore required, not optional. |
| **Run OpenSearch for the Dashboards UI** | Defeats the cost/operational goal: it still runs a full search/storage engine. The adapter removes that dependency entirely. |

**Trade-offs of the chosen design** (stateless translation proxy + embedded saved-object store):

- **+** No Elasticsearch/OpenSearch dependency; a fresh Kibana boots standalone.
- **+** The query/translation path is stateless and scales horizontally; the saved-object store is the only stateful seam.
- **−** Translation fidelity ceiling: ES features with no LogsQL equivalent are rejected with structured errors rather than emulated (see [Query Coverage](#query-coverage)).
- **−** Version coupling: Kibana's major must match the reported ES major, and VictoriaLogs' stats function set gates which ES features are translatable (see [Kibana Version Support](#kibana-version-support)).
- **−** Single-writer BoltDB limits saved objects to one replica unless the etcd backend is used.

## Query Coverage

The translator is an ES Query DSL → LogsQL pipeline: parse (`query/parser.go`) → walk via the `Handler` registry (`query/registry.go`) → format (`response/`). Every feature is either **translated** (with documented approximations) or **rejected** with a typed `unsupported_feature` 400 — nothing silently fails or returns wrong data. The agg plan is validated before any VictoriaLogs fetch, so an unsupported agg fails the whole request with no partial results and no wasted backend round-trip.

### Translated query types

| Family | ES query types | LogsQL translation |
|---|---|---|
| Match-all / none | `match_all`, `match_none` | `*` (match_none short-circuits to an empty result, no VL call) |
| Term-level | `term`, `terms` | `field:value`, `field:in(...)` |
| Range | `range` | `field:>=X AND field:<=Y`; `_time`/`@timestamp` ranges extracted to VL `start`/`end` with ES date-math (`now-15m`, `now-7d`, `now-1M`) |
| Boolean | `bool` (`must`/`filter` conjunctive, `should`, `must_not`) | `AND` / `OR` / `NOT`; empty bool/query → `*` |
| Full-text | `match`, `match_phrase`, `match_phrase_prefix`, `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string` | Phrase / token regex-contains (`field:~"..."`) with operator semantics |
| Lucene string | `query_string` | Best-effort, field-aware |
| Pattern | `wildcard`, `prefix` | `field:value*` pattern |
| Other term-level | `exists`, `regexp`, `fuzzy` | `field:*`, `field:~"re"`, regex-contains approximation |
| Wrappers | `constant_score`, `function_score`, `boosting`, `dis_max` | Delegate to inner query (boost/scoring ignored) |

### Translated aggregation types

| Category | ES kinds | Notes |
|---|---|---|
| Bucket (group) | `terms`, `date_histogram`, `histogram`, `auto_date_histogram`, `multi_terms`, `composite` (+`after` cursor), `global` | One VL `stats` query per bucket node; `terms`→`field`, `date_histogram`→`_time:interval`, `histogram`→`field:step`; `composite` `after` is a lexicographic filter |
| Bucket (conditional) | `filter`, `filters`, `range`, `date_range`, `ip_range`, `adjacency_matrix`, `missing`, `rare_terms` | One VL query per bucket — the bucket's condition is ANDed onto the base query (`(<base>) AND (<cond>) | stats ...`) |
| Metric | `avg`, `sum`, `min`, `max`, `stats`, `extended_stats`, `cardinality`, `value_count`, `percentiles` | Positional `__m<i>` columns; `extended_stats` derives variance/sum_of_squares in-proxy from count/avg/stddev |
| Pipeline (in-proxy) | `derivative`, `cumulative_sum`, `moving_avg`, `serial_diff`, `*_bucket` reductions (`avg_bucket`, `sum_bucket`, `min_bucket`, `max_bucket`, `stats_bucket`, `extended_stats_bucket`, `percentiles_bucket`), `bucket_sort` | Pure slice math over the formatted bucket tree (`response.applyPipelineAggs`) |

### Structured-error surface (rejected, typed 400)

These have no LogsQL equivalent and are rejected with `type: "unsupported_feature"` and a per-feature `reason`. The set is **pinned to VictoriaLogs v1.52.0** per the capability spike executed 2026-07-23 (see `docs/plans/archive/2026-07-23-query-agg-coverage.md`); upgrading VictoriaLogs may unlock some of these and should trigger a re-spike.

- **Queries:** `ids`, `intervals`, `terms_set`, `nested`, `has_child`, `has_parent`, `span_*`, `geo_*`, `more_like_this`, `script`, `script_score`, `percolate`, `distance_feature`, `rank_feature`, `pinned`, `knn`, `semantic`, `sparse_vector`, `text_expansion`, `weighted_tokens`.
- **Aggregations:** script-based pipelines (`bucket_script`, `bucket_selector`, `moving_fn`, `bucket_correlation`, `bucket_count_ks_test`), `significant_terms`/`significant_text`, `top_hits`, `nested`/`reverse_nested`/`children`/`parent`, `geo_*`, `matrix_stats`, `string_stats`, `weighted_avg`, `median_absolute_deviation`, `t_test`, `rate`, `sampler`, `diversified_sampler`, `random_sampler`, `ip_prefix`, `time_series`, `variable_width_histogram`, `boxplot`, `scripted_metric`, `top_metrics` (no `any_value`/`first_value` stats function in VL v1.52.0).

### Spike findings — VictoriaLogs v1.52.0 (2026-07-23)

| Capability | Available | Effect on translator |
|---|---|---|
| `count_if`, `_if` metric variants (`avg_if`/`sum_if`/...) | No | Conditional buckets use the per-bucket-query strategy instead |
| `any_value` / `first_value` | No | `top_metrics` is a structured error |
| `stddev` | Yes | `extended_stats` stddev is native; variance derived in-proxy |
| `stdvar` | No | Derived in-proxy from stddev |
| `in()`, `ipv4_range()`, `-field:*` (missing), `_time` mid-query | Yes | Used by `terms`, `ip_range`, `missing`, `date_range` |
| `sort by (c) limit N` asc/desc, multi-field `stats by (f1,f2)` | Yes | Used by `rare_terms`, `multi_terms`, `composite` |

## Kibana Version Support

Kibana validates both the **product** handshake (`X-Elastic-Product: Elasticsearch` header, served by the `proxy.ElasticProduct` middleware) and the **version** reported by `GET /` and `/_nodes`. The reported ES version is deployment config (`PROXY_ES_VERSION`, default `8.17.0`, validated `^\d+\.\d+\.\d+$`). Pairing rules:

- **Share the major** with the Kibana major.
- **Report a minor ≤ Kibana's minor** (Kibana refuses to connect to a newer-major or newer-minor backend).
- Set `PROXY_ES_VERSION` to match the Kibana you deploy.

| Kibana line | Status | Reason / action |
|---|---|---|
| **8.17.x** | Verified | Default target. A fresh Kibana 8.17 boots standalone and reaches `overall: available` (196/196 plugins); Discover renders VictoriaLogs documents; data views + Stack Management work. |
| **8.x (other)** | Needs config | Works once `PROXY_ES_VERSION` is set to the matching `8.x.y` (share major, ≤ minor). |
| **8.18+** | Needs config | Kibana minor must be ≥ reported ES minor — bump `PROXY_ES_VERSION`. |
| **9.x** | Needs verification | Set `PROXY_ES_VERSION=9.x.y`; not yet exercised by the matrix harness (backlog). |
| **7.17.x** | Unsupported (documented) | Requires the Kibana 7.17 saved-object migration, which the adapter does not implement. Tracked as a backlog item. |
| **OpenSearch Dashboards** | Out of scope | Not verified by the compatibility plan; the ES-compatible surface is expected to overlap but is not part of the support matrix. |

A repeatable matrix harness (`scripts/kibana-matrix.sh`, `docker/docker-compose.kibana-matrix.yml`) boots each Kibana tag against the proxy and smoke-tests boot + data view + Discover-style search + dashboard save.

## Kibana Feature Compatibility

Validated against a stock Kibana **8.17.0** on 2026-07-31 by driving the UI (Playwright): ingest live logs into VictoriaLogs, create a `logs` data view, and exercise each app/control, attributing every failed Kibana API call to the page that triggered it.

### Working — core log-analytics surface

| App / control | Status |
|---|---|
| Discover — document render, KQL + Lucene search, filters, columns, document expand, Inspect, save/share, time picker, histogram | ✅ |
| Lens, Visualize Library, Dashboards (create + list) | ✅ load and operate (aggregations via the validated translator) |
| Stack Management — Data Views, Saved Objects, Advanced Settings | ✅ |
| Dev Tools, Alerts/Rules, ML, Maps, Home | ✅ load |

### Gaps — adapter-side (tracked in [roadmap](roadmap.md))

| App / control | Call | Status |
|---|---|---|
| Discover "Try ES\|QL" | `POST /_query`, `POST /_query/async` | **Partial** — `FROM \| WHERE \| STATS \| SORT \| EVAL \| LIMIT` (+ the `filter` time window) returns an ES\|QL `{columns, values}` table from VictoriaLogs; WHERE grouping-parens/other functions are rejected with `unsupported_feature`. Kibana's ES\|QL *renderer* still crashes on init (separate Kibana-side issue). |
| Kibana boot (plugin index admin) | `PUT /{index}`, `POST /{index}/_update_by_query` / `/_delete_by_query`, `PUT /{index}/_settings` | **Fixed** — acknowledged / no-op'd. A fresh Kibana 8.17 now boots to `available` in ~18s with zero index-admin errors. |
| `top_hits` aggregation | `_search` with a top-level or bucket-nested `top_hits` | **Supported** — top N docs via VL `sort by (...) limit N`, per bucket for `terms` (point) and `histogram` (range) nesting. `top_hits` under `date_histogram` is not yet supported. |

### Gaps — Kibana-server-side (not ES endpoints; outside adapter scope)

These failed in validation but are Kibana's own `/internal/…` / `/api/…` routes served on :5601, which the adapter never receives. The adapter supplies the ES primitives (`_cat/indices`, `_search` terms aggregations) they build on; the residual gap is Kibana's routing / feature state.

| App / control | Kibana route | Effect |
|---|---|---|
| Discover value autocomplete | `POST /internal/kibana/suggestions/values/*` → 404 | No field-value typeahead (queries still run). |
| Stack Management > Index Management | `GET /api/index_management/indices` → 404 | Index list empty. |
| Every page | `GET /internal/security/user_profile` → 404 | Cosmetic; pages render fine. |

### Out of scope — require a full Elasticsearch

| App | Failing calls | Why |
|---|---|---|
| Security | `/api/detection_engine/{index,privileges,rules/_find}` → 500 | Need `.siem` indices / detection engine. |
| Fleet | `/api/fleet/{agents/setup,check-permissions,epm/packages}` → 403 | Need Elastic Agent + full ES. |
| APM | `/internal/apm/{suggestions,time_range_metadata}` → 500 | Need APM indices. |
| Observability Overview | `/internal/apm/observability_overview`, `/internal/uptime/snapshot/count` → 500 | Need APM / uptime backends. |
| Upgrade Assistant | `/api/upgrade_assistant/{es_deprecations,status}` → 404 | Need ES deprecation APIs. |

## Non-Functional Requirements & Failure Modes

| Concern | Behavior |
|---|---|
| Translation latency | Stateless, CPU-bound; benchmark target <5 ms per query (`request_duration_seconds`, `translation_duration_seconds`). |
| Unsupported feature | Typed 400 `unsupported_feature` with `kind`/`feature`/`reason`; `translation_errors_total{category="unsupported"}`; all-or-nothing per request; agg plan validated before the VL hits fetch. |
| Backend failure | VL errors surface as ES-shaped 5xx; counted in `backend_errors_total`. |
| Version drift | Kibana ⇄ reported-ES major/minor mismatch → Kibana refuses to boot; operator aligns `PROXY_ES_VERSION`. |
| VL capability drift | Stats functions absent in the pinned VL version (above) make the corresponding ES features structured errors; a VL upgrade requires a re-spike. |
| Client storms | Per-client-IP token bucket → 429 + `Retry-After`; `rate_limited_total` (per replica). |
| Saved-object concurrency | BoltDB: single-writer, 5 s open-lock timeout. etcd: shared dataset, last-write-wins (ADR-013); optimistic compare-and-swap is a backlog item. |
| Large exports | Streaming `_search` past `PROXY_STREAM_THRESHOLD` keeps adapter memory flat. |
| Observability | OTel OTLP/gRPC tracing (`PROXY_OTLP_ENDPOINT`), Prometheus `/metrics`, structured slog with request IDs. |

## Config

YAML (`PROXY_CONFIG`) or env vars (see [README](../README.md) for the full table). Key backends: VictoriaLogs URL, saved-object store, etcd endpoints, tenant routing, reported ES version.

## Observability

OpenTelemetry (`PROXY_OTLP_ENDPOINT`), Prometheus metrics, structured logging (`json` / `text`).
