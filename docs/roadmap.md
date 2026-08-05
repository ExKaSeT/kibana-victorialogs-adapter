---
title: "Roadmap"
type: roadmap
status: current
last_checked: 2026-08-05
---

# Roadmap

## v0.1.0 (initial release)

The first release: a single-binary Go API gateway that lets Kibana /
OpenSearch Dashboards use VictoriaLogs as the log backend — **no Elasticsearch
required**. ES Query DSL is translated to LogsQL on the fly, saved objects live
in an embedded store (BoltDB / memory / etcd), and the ES cluster / security
surface is stubbed in-process so a stock Kibana boots standalone. A Kibana 8.17
browser validation run confirmed the full log-analytics surface works end to
end: a stock Kibana boots to `overall: available` (196/196 plugins); Discover
renders VictoriaLogs documents and KQL/Lucene search, filters, columns,
document expand, Inspect, save/share, the time picker, and the histogram all
function; Lens / Dashboards / Visualize Library, Data Views, Saved Objects, and
Dev Tools load and operate.

### Queries — ES DSL → LogsQL

- [x] Term-level: `match_all`, `term`, `range`, `bool`, `query_string`, `wildcard`, `exists`, `prefix`, `terms`, `regexp`, `fuzzy` (`field:~"pattern"`; fuzzy approximated as regex contains)
- [x] Full-text: `match`, `match_phrase`, `match_phrase_prefix`, `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string`
- [x] Wrappers: `constant_score`, `function_score`, `boosting`, `dis_max`, `match_none` (empty-result short-circuit)
- [x] ES|QL subset (`POST /_query`, `POST /_query/async`) — `FROM`, `WHERE` (comparisons, `LIKE`, `IN`, AND/OR/NOT; string/number/boolean literals), `STATS` (count/avg/sum/min/max with `BY` grouping), `SORT`, `EVAL` (arithmetic `+ - * /` with precedence + parens, computed in-proxy), `KEEP`, `LIMIT`, plus the request body's Query DSL `filter`

### Aggregations — over VictoriaLogs `stats`

- [x] Buckets: `terms`, `date_histogram` (correct epoch-millis keys, real counts, query-filtered), numeric `histogram`, `filter`, `filters`, `range`, `date_range`, `ip_range`, `adjacency_matrix`, `missing`, `rare_terms`, `multi_terms`, `composite` (after-cursor), `auto_date_histogram`, `global` — one VL query per bucket node, reassembled into the ES aggregation tree
- [x] Metrics: `avg`, `sum`, `min`, `max`, `cardinality`, `value_count`, `percentiles`, `stats`, `extended_stats` — at any bucket depth
- [x] Pipeline (in-proxy): `derivative`, `cumulative_sum`, `moving_avg`, `serial_diff`, `*_bucket` reductions
- [x] `top_hits` — top-level (top N docs) and nested under `terms` (point filter) or `histogram` (numeric range) buckets
- [x] Nested bucket sub-aggregations

### Saved objects & storage

- [x] Embedded saved-object store — BoltDB (file, default), memory (ephemeral), or etcd (shared cluster for HA replicas); `PROXY_STORE=bolt|memory|etcd`
- [x] Saved-object migration v2 over the store (multi-index GET, clone/reindex/pit/tasks, `search_after`, mapping merge) + a saved-object aggregation engine so `taskManager` runs
- [x] `_scroll` API with configurable TTL
- [x] Streaming `_search` for large result sets — `size >= search.stream_threshold` (default 1000, `PROXY_STREAM_THRESHOLD`) streams VL NDJSON to the wire per hit; memory stays flat for large exports
- [x] BoltDB backup / snapshot endpoint — `GET /_savedobjects/backup` streams a consistent, restorable hot snapshot
- [x] `_msearch` ES responses envelope — returns a single `application/json` `{"responses":[...]}` object (one entry per header/body pair)

### Kibana compatibility surface

- [x] Security stub — `/_security/_authenticate`, `/_security/_has_privileges`
- [x] Metadata stubs for Kibana startup — `/_xpack`, `/_license`, `/_ml`, cluster, nodes; ES product/version handshake (`X-Elastic-Product` header, `GET /` root info)
- [x] Index-admin stubs — `PUT /{index}` (create), `POST /{index}/_update_by_query` / `/_delete_by_query`, `PUT /{index}/_settings` acknowledged/no-op-counted to clear boot/migration noise
- [x] Configurable reported ES version — `PROXY_ES_VERSION` (default `8.17.0`); Kibana version matrix in [RFC.md](RFC.md#kibana-version-support)

### Operational

- [x] Prometheus metrics (`/metrics`) + PrometheusRule alerting
- [x] Health endpoint (`/health`, `/health/ready`)
- [x] OpenTelemetry tracing (OTLP/gRPC)
- [x] Per-client-IP rate limiting — token bucket, XFF-aware, 429 + `Retry-After`, `rate_limited_total` metric
- [x] Multi-tenancy — glob index patterns → VictoriaLogs `AccountID`/`ProjectID` tenants (`tenants:` config / `PROXY_TENANTS`)
- [x] Field cache with TTL
- [x] Structured `unsupported_feature` errors — every untranslatable query/agg is rejected with a typed 400 + reason (nothing silently fails)
- [x] Served OpenAPI spec — `GET /openapi.yaml` (embedded; `make openapi-lint`)
- [x] YAML config with env override

### Deployment

- [x] Docker Compose dev stack (VictoriaLogs + log generator + proxy + Kibana)
- [x] Kubernetes manifests + Helm chart

> **ES|QL caveat (Kibana bug — not adapter-fixable):** Kibana 8.17's Discover ES|QL throws `Cannot read properties of undefined (reading 'startsWith')` on **any** ES|QL query. Root-caused to `@kbn/esql-validation-autocomplete/src/shared/helpers.js` — `getColumnByName` does an unguarded `columnName.startsWith(...)` and receives `undefined` when Kibana's ES|QL validation builds a column node without a name. The adapter's ES|QL responses and `_field_caps` are spec-compliant. The 8.17 JS bug is version-specific — gone in Kibana 8.18 (verified: adapter `/_query` returns 200 there). Kibana 8.18's ES|QL editor still has its own server-side issues that block the UI; the fix belongs in Kibana.

## Backlog (unscheduled)

### In scope — logs-adapter features

- [ ] **ES|QL expansion** — translate `EVAL`, `LIKE`/`IN`, parentheses, and more functions so full ES|QL queries work (FROM/WHERE/STATS/SORT/LIMIT already supported).
- [ ] `top_hits` under `date_histogram` (calendar-interval time math)
- [ ] Verify Kibana 9.x against the stubs (set `PROXY_ES_VERSION=9.x`, run the matrix harness)
- [ ] Kibana 7.17 saved-object migration
- [ ] TLS/mTLS termination in the adapter itself (today: terminate at the ingress/LB)
- [ ] Optimistic concurrency (compare-and-swap) for etcd-backed writes

### Kibana-server-side — not directly adapter-fixable

These surfaced as failures during validation but are **Kibana's own server routes** (`/internal/…`, `/api/…` served on :5601), not Elasticsearch endpoints — the adapter never receives them. The adapter already provides the ES primitives they build on; the residual gap is Kibana's own routing / feature state, outside this project's scope:

- **Field-value suggestions** (`POST /internal/kibana/suggestions/values/*`) — Discover query-bar value typeahead.
- **Index Management UI** (`GET /api/index_management/indices`) — Stack Management index list.
- **Security user profile** (`GET /internal/security/user_profile`) — cosmetic 404 on every page.

### Out of scope — require a full Elasticsearch (documented; not emulated)

- Security / Detection Engine (`/api/detection_engine/*`, `.siem` indices), Fleet / EPM (`/api/fleet/*`, Elastic Agent), APM (`/internal/apm/*`, APM indices), and the Upgrade Assistant (`/api/upgrade_assistant/*`, ES deprecation APIs). These need Elasticsearch indices/services a logs backend cannot provide; they fail loudly and Kibana stays `available`.
