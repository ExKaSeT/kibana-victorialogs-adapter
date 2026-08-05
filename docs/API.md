---
title: "API Reference — Kibana-VictoriaLogs Adapter"
type: project-doc
status: current
last_checked: 2026-07-31
---

# API Reference

The adapter exposes an Elasticsearch-shaped HTTP API so a stock Kibana /
OpenSearch Dashboards client boots against it without modification. This is the
human-readable reference; the machine-readable contract is served at
`GET /openapi.yaml` ([openapi.yaml](openapi.yaml)) and is the canonical source.

Every response carries `X-Elastic-Product: Elasticsearch` (set by the
`proxy.ElasticProduct` middleware) and the root / `_nodes` stubs report the
configured ES version — both are required by Kibana's product and version
checks.

## How requests are routed

The `PathClassifier` maps each request to one of five routes. Everything outside
these routes returns a 404 JSON body.

```mermaid
flowchart TD
    REQ[Incoming HTTP Request] --> CL{PathClassifier}
    CL -->|".kibana*  /api/saved_objects/*<br>_bulk _mget _pit _reindex _tasks<br>root /_search (PIT)"| SO[Saved-object engine<br>bolt / memory / etcd]
    CL -->|"/_security/*"| SEC[Security stub]
    CL -->|"POST */_search  */_msearch<br>*/_async_search  */_search/scroll"| VL[VictoriaLogs<br>ES DSL → LogsQL]
    CL -->|"/  /_cluster/*  /_nodes<br>/_xpack /_license /_ml /_cat<br>/_mapping /_field_caps /_resolve<br>templates / data streams / ILM / SLM"| META[In-process metadata stubs]
    CL -->|everything else| NF[404 JSON]
```

| Route | Trigger | Backend |
|---|---|---|
| Saved objects | `/.kibana*`, `/api/saved_objects/*`, and SO/migration ops (`/_alias*`, `/_pit`, `/_reindex`, `/_tasks*`, `/_mget`, root `POST /_search` (pit), root `/_bulk`) | Saved-object engine (`bolt` / `memory` / `etcd`) |
| Security | `/_security/*` | `metadata.SecurityHandler` stub |
| Log query | `POST <index>/_search`, `*/_msearch`, `*/_async_search`, `*/_search/scroll`; `GET/DELETE /_async_search/*` | VictoriaLogs (ES DSL → LogsQL) |
| Metadata | `/`, `/_cluster/*`, `/_nodes`, `/_xpack`, `/_license`, `/_ml`, `/_cat`, `/_resolve`, `/_stats`, index templates / component templates / data streams / ILM / SLM / snapshots / rollup / enrich / remote, and index-scoped `*/_field_caps`, `*/_stats`, `*/_mapping` | In-process ES-compatible stubs |
| Default | everything else | 404 JSON |

## Translated surface (ES → LogsQL)

### Search APIs

| Method & path | Support | Notes |
|---|---|---|
| `POST /{index}/_search` | **translated** | Query DSL → LogsQL; aggs attach one VL `stats` query per bucket node. `size >= PROXY_STREAM_THRESHOLD` streams hits to the wire. |
| `POST /_search` | **savedobjects** | Root search is a saved-object PIT search (no VL call). |
| `POST /{index}/_msearch` | **translated** | NDJSON header/body pairs; each pair reuses the full `_search` path. Returns a single `application/json` object `{"responses":[...]}` with one ES response per pair. |
| `POST /{index}/_async_search` | **translated** | Executed synchronously and returned in the `_async_search` envelope (`is_running=false`). |
| `GET /_async_search/{id}` | **stubbed** | Returns a completed envelope. |
| `DELETE /_async_search/{id}` | **stubbed** | `{ "acknowledged": true }`. |
| `POST /_search/scroll` | **translated** | Scroll contexts expire after `PROXY_SCROLL_TTL` (default `1m`). |
| `POST /_query`, `POST /_query/async` | **partial** | ES\|QL — `FROM \| WHERE (comparisons, LIKE, IN, AND/OR/NOT) \| STATS \| SORT \| EVAL (arithmetic) \| LIMIT` (plus the `filter` time window) translates to VictoriaLogs and returns an ES\|QL `{columns, values}` table; WHERE grouping-parens/other functions are rejected with a typed `unsupported_feature`. See [roadmap](roadmap.md). |

### Saved-object APIs

| Method & path | Support |
|---|---|
| `GET/POST/PUT/DELETE /.kibana/{path}` | **savedobjects** |
| `GET /api/saved_objects/{type}/{id}` | **savedobjects** |
| `POST /_bulk` | **savedobjects** (index/create/update/delete ops) |
| `POST /_mget` | **savedobjects** |
| `POST/DELETE /_pit` | **savedobjects** |
| `POST /_reindex` | **savedobjects** |
| `GET /_task/{id}` | **savedobjects** (stub) |
| `GET /_alias`, `POST /_aliases` | **savedobjects** |

### Metadata APIs (all stubbed)

`GET /`, `/_cluster/health`, `/_nodes`, `/_xpack`, `/_license`, `/_ml`,
`/_cat/indices`, `/_resolve/index/{name}`, `/_index_template/{name}`,
`/_component_template/{name}`, `/_data_stream/{name}`, `/_ilm/policy/{name}`,
`/_slm/policy/{name}`, `/_snapshot`, `/_rollup`, `/_enrich`, `/_remote`,
`/{index}/_mapping`, `/{index}/_stats`.

`GET /{index}/_field_caps` is **translated**: it exposes VictoriaLogs fields
(via `/select/logsql/field_names`) with `_time` surfaced as `@timestamp` (date).

### Security APIs (all stubbed)

| Method & path | Behavior |
|---|---|
| `GET /_security/_authenticate` | Returns a stubbed user so Kibana's auth probe succeeds. |
| `POST /_security/_has_privileges` | Returns all-true privileges so Kibana's UI is ungated. |

The adapter performs no real authentication; terminate authn/authz at the
ingress / LB in front of it.

### Admin endpoints

| Method & path | Purpose |
|---|---|
| `GET /health` | Liveness probe. |
| `GET /health/ready` | Readiness probe (checks VictoriaLogs; 503 while draining or VL unreachable). |
| `GET /metrics` | Prometheus exposition. |
| `GET /_savedobjects/backup` | Consistent BoltDB snapshot; **501** on non-bolt engines (use `etcdctl snapshot save` for etcd). |
| `GET /openapi.yaml` | This OpenAPI specification. |

## Query DSL coverage

Translated families (full table and LogsQL mapping in
[RFC.md](RFC.md#translated-query-types)):

- **Match-all / none:** `match_all`, `match_none` (short-circuits to empty).
- **Term-level:** `term`, `terms`, `range`, `exists`, `prefix`, `wildcard`,
  `regexp`, `fuzzy`.
- **Boolean:** `bool` (`must`/`filter` conjunctive, `should`, `must_not`).
- **Full-text:** `match`, `match_phrase`, `match_phrase_prefix`,
  `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string`.
- **Lucene string:** `query_string` (best-effort, field-aware).
- **Wrappers:** `constant_score`, `function_score`, `boosting`, `dis_max`
  (delegate to inner query; boost/scoring ignored).

`_time` / `@timestamp` ranges are extracted to LogsQL `start` / `end` with ES
date-math (`now-15m`, `now-7d`, `now-1M`).

## Aggregation coverage

`query.BuildAggPlan` emits one VictoriaLogs `stats` query per bucket node,
carrying that node's metric children as positional `__m<i>` columns; the plan is
**validated before any VL fetch**, so an unsupported agg fails the whole request
with no partial results. Full table in [RFC.md](RFC.md#translated-aggregation-types).

- **Bucket (group):** `terms`, `date_histogram`, `histogram`,
  `auto_date_histogram`, `multi_terms`, `composite` (+`after` cursor), `global`.
- **Bucket (conditional, one VL query per bucket):** `filter`, `filters`,
  `range`, `date_range`, `ip_range`, `adjacency_matrix`, `missing`, `rare_terms`.
- **Metric:** `avg`, `sum`, `min`, `max`, `stats`, `extended_stats`,
  `cardinality`, `value_count`, `percentiles`.
- **Documents:** a top-level `top_hits`, or one nested under a `terms`
  (point filter) or `histogram` (numeric range) bucket, returns the top N docs
  (VL `sort by … limit N`, per bucket when nested) under
  `aggregations.<name>.hits`; `top_hits` under `date_histogram` is not supported.
- **Pipeline (computed in-proxy by `response.applyPipelineAggs`):** `derivative`,
  `cumulative_sum`, `moving_avg`, `serial_diff`, the `*_bucket` reductions
  (`avg_bucket`, `sum_bucket`, `min_bucket`, `max_bucket`, `stats_bucket`,
  `extended_stats_bucket`, `percentiles_bucket`), `bucket_sort`.

## Error model

All errors are ES-shaped JSON bodies:

```json
{
  "error": {
    "root_cause": [{ "type": "unsupported_feature", "reason": "<message>" }],
    "type":       "unsupported_feature",
    "reason":     "<message>"
  },
  "status": 400
}
```

| Category | HTTP | `error.type` | When |
|---|---|---|---|
| Unsupported feature | 400 | `unsupported_feature` | ES query / aggregation has no LogsQL equivalent. Carries `kind` (`query` / `aggregation` / `pipeline-agg`), `feature`, and `reason` in the WARN log line; counted as `translation_errors_total{category="unsupported"}`. |
| Parse / malformed body | 400 | `status_exception` | JSON or NDJSON body failed to parse. Counted as `translation_errors_total{category="parse"}`. |
| Backend failure | 502 | `status_exception` | VictoriaLogs error. Counted in `backend_errors_total`. |
| Rate limited | 429 | — | Per-client-IP token bucket exhausted; carries `Retry-After`. Counted in `rate_limited_total`. |

### Structured unsupported-feature set

These have no LogsQL equivalent as of VictoriaLogs **v1.52.0** and are rejected
with `unsupported_feature`. The set is **pinned to VL v1.52.0** per the
capability spike on 2026-07-23; upgrading VictoriaLogs may unlock some and
should trigger a re-spike (see [RFC.md](RFC.md#spike-findings--victorialogs-v1520-2026-07-23)).

- **Queries:** `ids`, `intervals`, `terms_set`, `nested`, `has_child`,
  `has_parent`, `span_*`, `geo_*`, `more_like_this`, `script`, `script_score`,
  `percolate`, `distance_feature`, `rank_feature`, `pinned`, `knn`, `semantic`,
  `sparse_vector`, `text_expansion`, `weighted_tokens`.
- **Aggregations:** script pipelines (`bucket_script`, `bucket_selector`,
  `moving_fn`, `bucket_correlation`, `bucket_count_ks_test`),
  `significant_terms` / `significant_text`, `top_hits` (under date_histogram; top-level, terms- and histogram-nested are supported), `nested` /
  `reverse_nested` / `children` / `parent`, `geo_*`, `matrix_stats`,
  `string_stats`, `weighted_avg`, `median_absolute_deviation`, `t_test`, `rate`,
  `sampler` / `diversified_sampler` / `random_sampler`, `ip_prefix`,
  `time_series`, `variable_width_histogram`, `boxplot`, `scripted_metric`,
  `top_metrics` (no `any_value` / `first_value` stats function in VL v1.52.0).

## `PROXY_ES_VERSION` pairing rules

Kibana validates both the **product** handshake (`X-Elastic-Product:
Elasticsearch` header) and the **version** reported by `GET /` and `/_nodes`.
The reported ES version is deployment config — `PROXY_ES_VERSION`
(default `8.17.0`, validated `^\d+\.\d+\.\d+$`).

- **Share the major** with the Kibana major.
- **Report a minor ≤ Kibana's minor** (Kibana refuses to connect to a
  newer-major or newer-minor backend).
- Set `PROXY_ES_VERSION` to match the Kibana you deploy.

| Kibana line | Status | Action |
|---|---|---|
| **8.17.x** | Verified | Default. Boots standalone, `overall: available` (196/196 plugins). |
| **8.x (other)** | Works | Set `PROXY_ES_VERSION` to the matching `8.x.y`. |
| **9.x** | Needs verification | Set `PROXY_ES_VERSION=9.x.y`; not yet exercised by the matrix harness. |
| **7.17.x** | Unsupported | Requires the Kibana 7.17 saved-object migration (not implemented). |

## Response shape (translated `_search`)

```json
{
  "took": 12,
  "hits": {
    "total": { "value": 1, "relation": "eq" },
    "hits": [
      {
        "_index": "logs",
        "_id": "abc123",
        "_source": { "@timestamp": "2026-05-30T00:00:00Z", "level": "info", "message": "hello" }
      }
    ]
  },
  "aggregations": { "...": "..." }
}
```

`_time` is mapped to `@timestamp`; the matching `total` is recovered via a
dedicated `stats count()` pipeline so it is exact (not an estimate); multi-level
aggregation trees are reassembled from the per-node stats results by
`response.FormatAggsMulti`. Honored request parameters: `size`, `from` /
`search_after`, `sort`, `rest_total_hits_as_int`, `track_total_hits`.

## References

- [openapi.yaml](openapi.yaml) — canonical machine-readable contract (served at `GET /openapi.yaml`).
- [RFC.md](RFC.md) — query/agg coverage matrix, Kibana version support, NFRs.
- [architecture.md](architecture.md) — system design and translation pipeline.
