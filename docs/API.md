---
title: "API Reference — kibana-victorialogs-adapter"
type: project-doc
status: current
last_checked: 2026-11-24
---

# API Reference

The adapter exposes a subset of the Elasticsearch HTTP API for Kibana.
See the [verified stack and workflows](../README.md#tested-versions).

The machine-readable endpoint reference is served at
`GET /openapi.yaml`. [OpenAPI specification](openapi.yaml)

Every response carries `X-Elastic-Product: Elasticsearch` (set by the
`proxy.ElasticProduct` middleware) and the root / `_nodes` stubs report the
configured ES version — both are required by Kibana's product and version
checks.

## How requests are routed

| Route | Trigger | Backend |
|---|---|---|
| Saved objects | `/.kibana*`, `/api/saved_objects/*`, and SO/migration ops (`/_alias*`, `/_pit`, `/_reindex`, `/_tasks*`, `/_mget`, root `POST /_search` (pit), root `/_bulk`) | Embedded bbolt database |
| Security | `/_security/*` | `metadata.SecurityHandler` stub |
| Log query | Indexed `_search`, root and indexed `_msearch`, `_async_search`, scroll continuation, and the partial ES\|QL endpoints `/_query` and `/_query/async` | Translated log reads against VictoriaLogs |
| Metadata | Logical log index declarations, default search fields, field capabilities, and compatibility responses for cluster metadata such as `/_nodes`, `/_license`, ILM, snapshots, and templates | Stored mappings and settings, cached field discovery, or stubs depending on the endpoint |
| Default | everything else | 404 JSON |

## Translated surface (ES → LogsQL)

### Search APIs

| Method & path | Support | Notes |
|---|---|---|
| `POST /{index}/_search` | **translated** | Query DSL → LogsQL. Supports bounded pages ordered by `@timestamp` and `_doc` with `search_after`. Plain hit requests can stream. |
| `POST /_search` | **savedobjects** | Root search is a saved-object PIT search (no VL call). |
| `POST /_msearch`, `POST /{index}/_msearch` | **translated** | NDJSON header/body pairs. Each pair reuses the indexed search execution path and yields an independent result in `{"responses":[...]}`. |
| `POST /{index}/_async_search` | **translated** | Executed synchronously and returned in the `_async_search` envelope (`is_running=false`). |
| `GET /_async_search/{id}` | **stubbed** | Returns a completed envelope with empty hits. Submission executes synchronously and saves no result for retrieval. |
| `DELETE /_async_search/{id}` | **stubbed** | Acknowledges the request. There is no running job to cancel. |
| `POST /_search/scroll` | **translated** | Scroll contexts expire after `PROXY_SCROLL_TTL` (default `1m`). |
| `POST /_query`, `POST /_query/async` | **partial** | Limited ES\|QL translation returns a `{columns, values}` table. See [ES\|QL limitations](#esql-limitations). |

Cancellation follows the original HTTP request. When Kibana or another caller cancels its request to the adapter, the adapter cancels the active VictoriaLogs search or aggregation through the request context. A browser-side cancellation reaches the adapter when Kibana closes the corresponding upstream request. Shared field discovery uses its own timeout. [Field discovery cache](SETUP.md#field-discovery-cache)

Each `_msearch` item selects a VictoriaLogs tenant using its NDJSON header index
and the first matching `PROXY_TENANTS` rule. When the header omits the index,
an indexed request uses the URL index and a root request uses the default
`logs` selector. A single item spanning multiple tenants returns an
`unsupported_feature` error in that item. Other items in the same batch can
query their own tenants. Each adapter connects to one VictoriaLogs URL.

For a single concrete `_msearch` target other than `logs` or `_all`,
routed by `PROXY_TENANTS` to a non-default VictoriaLogs tenant, an empty
result triggers an existence check. A declaration
via `PUT /{index}` or any retained row in that tenant makes the target available.
Otherwise the item returns `index_not_found_exception` with status 404. Set
`ignore_unavailable: true` in the NDJSON header to accept an empty result.

For eligible Discover searches sorted by `@timestamp` and then `_doc`, with
`from=0` and no collapse, VictoriaLogs selects a page plus one lookahead row
in the requested direction. The adapter reads the full boundary group when
needed to order equal timestamps, using millisecond precision for `date` and
nanosecond precision for `date_nanos`. On `search_after`, it reads the cursor's
timestamp group and limits the remaining read. Exact totals and aggregations
use the original filter and time window.

Date sorts use the logical index mapping and default to epoch milliseconds for
`date` and epoch nanoseconds for `date_nanos`. The time sort supports the default
format and `strict_date_optional_time_nanos`. `date` also accepts
`strict_date_optional_time`. `_doc` uses a stable numeric key derived from the
hit identity. Pass the returned sort tuple unchanged as `search_after` with
`from=0`. The adapter limits `from + size` to 10,000.

For requests fetching hits (`size > 0`), a nonzero `from`, `collapse`, other
sort fields, and time sort options outside the bounded paging path return HTTP
400 with `unsupported_feature` and the reason. The adapter rejects these requests
before it reads documents, counts matches, or fetches aggregations from VictoriaLogs.
The same contract applies to `_async_search`. In `_msearch`, the error appears
in the affected item. Unsorted requests use `size` to limit the backend page.
Aggregation-only requests (`size: 0`) still follow the aggregation and count path.
Legacy scroll uses the backend timestamp order and requires `from=0` with
no `search_after` or `collapse`.

Indexed `_search` can stream hits in a single JSON response when `size` meets
`PROXY_STREAM_THRESHOLD` (default `1000`). Ordered searches, aggregations,
scroll, highlighting and the `rest_total_hits_as_int=true` response format use
the buffered response path. Highlighting covers exact keyword `match_phrase`
values in requested fields. [Search response streaming settings](SETUP.md#search-response-streaming)

### ES|QL limitations

Kibana sends Elasticsearch Query DSL for Classic Discover with KQL. ES|QL uses a
separate API with its own translator and response format.
[ES|QL comparison results](compatibility/archive/TEST-SPEC-STATUS.md#повтор-esql-1-декабря-2026-года)

- `FROM` accepts a single index or pattern. The selector supplies field
  mappings and resolves `PROXY_TENANTS`. Selectors that resolve to the same
  VictoriaLogs tenant share its data.
- `WHERE` accepts simple comparisons, `LIKE`, `IN` and Boolean operators
  without parenthesized groups. Named scalar values are supplied in `params`
  as single-entry objects, for example `[{"_tstart":"2018-04-10T00:00:00Z"}]`.
  The request's Query DSL `filter` applies before the pipeline. Its `match`
  uses text matching when the field type is unknown.
- The pipeline supports field sorting, `KEEP`, `LIMIT` and `STATS` with
  `COUNT`, `AVG`, `SUM`, `MIN` and `MAX`. Arithmetic `EVAL` supports
  subsequent `EVAL`, `KEEP` and `LIMIT` stages. Fixed-duration `DATE_TRUNC`
  on a date field requires an immediately following `STATS` with that alias
  as the sole grouping field. The default output cap is 1,000 rows. Explicit
  `LIMIT` values are capped at 10,000.
- `/_query/async` completes inline and returns top-level `columns` and
  `values`. Background execution and result retrieval by ID are unsupported.

### Saved-object APIs

| Method & path | Support |
|---|---|
| `GET/POST/PUT/DELETE /.kibana/{path}` | **savedobjects** |
| `GET /api/saved_objects/{type}/{id}` | **savedobjects** |
| `POST /_bulk` | **savedobjects** (index/create/update/delete ops) |
| `POST /_mget` | **savedobjects** |
| `POST /.kibana*/_pit`, `DELETE /_pit` | **savedobjects** |
| `POST /_reindex` | **savedobjects** |
| `GET /_tasks/{id}` | **savedobjects** (stub) |
| `GET /_alias`, `POST /_aliases` | **savedobjects** |

Send logs directly to VictoriaLogs. The adapter's `/_bulk` writes saved
objects. On logical log indices, `_update_by_query` and `_delete_by_query`
return zero updated or deleted documents and leave VictoriaLogs data intact.

### Metadata APIs

`PUT /{index}` accepts `mappings.properties` for a logical log index. The adapter
persists the declaration and uses it for field capabilities, sorting, and
type-aware query translation.

For indices without a declared mapping, the adapter exposes discovered string
fields as `text` with an aggregatable `.keyword` subfield and no `ignore_above`
threshold. A real field with the same name takes precedence over the generated
subfield. The VictoriaLogs field list provides names, so declare types such as
numeric and boolean when the data view needs them. `@timestamp` is still a date.
Field discovery uses the default VictoriaLogs tenant over its full retention.
After the default `5m` TTL, the first request that needs inferred fields
starts a background refresh and uses the last successful list. Use the
`.keyword` subfield for exact matching on inferred `text` fields. Configured
stream fields use the rules in [Stream fields](#stream-fields). [Field cache settings](SETUP.md#field-discovery-cache)

Keyword multi-fields derive their values from the parent scalar field. For
example, `container.labels.sage_env.keyword` supports Discover's **Top values**
and **+ / −** while the parent remains searchable as `text`. The adapter uses
the parent in VictoriaLogs filters and aggregations when all selected index
definitions agree on the source. It applies the keyword subfield's comparison
rules to exact filters, wildcards, and clauses inside AND, OR, and negation.
Existence and exact empty-string filters use the parent's empty-value marker
when present. A physical dotted field keeps its own definition and value.

For Top values, `terms`, `value_count` and other supported aggregations, the
adapter reads the source column and returns the buckets or metrics under the
original Kibana aggregation names. Required exact stream selectors stay in
the initial filter. Mapping and field capabilities continue to advertise the
keyword subfield, and hit sources contain the original stored fields.
Sorting and collapse on virtual subfields remain outside the supported
search options. Virtual subfield aggregation follows the existing scalar
behavior for arrays and explicit empty values.

New log mapping requests that include `ignore_above` return HTTP 400 with
the field name. Remove the parameter before sending `PUT /{index}` or
`PUT /{index}/_mapping`. The latter retains its compatibility behavior for
other mapping updates. Previously stored declarations remain readable as
written through `GET /{index}/_mapping`. Their limits are ignored during
search, so long values are now available through `.keyword` in filters and
aggregations, including values excluded by an old limit. When replacing a
declaration with `PUT /{index}`, include all fields its data view uses.

`PUT /{index}/_settings` accepts the flat `index.query.default_field` setting
as a field name or list of field names. It is stored per log index. A `null`
value restores the default search across log fields. Kibana's fieldless
`multi_match` uses this setting when present.

`GET /`, `/_cluster/health`, `/_nodes`, `/_xpack`, `/_license`, `/_ml`,
`/_cat/indices`, `/_resolve/index/{name}`, `/_index_template/{name}`,
`/_component_template/{name}`, `/_data_stream/{name}`, `/_ilm/policy/{name}`,
`/_slm/policy/{name}`, `/_snapshot`, `/_rollup`, `/_enrich`, `/_remote`,
`/{index}/_stats`.

These endpoints provide compatibility responses. Elasticsearch cluster
administration, lifecycle policies, snapshots, ML, and index templates do not
manage VictoriaLogs.

`GET /{index}/_mapping` returns declared mappings for matching indices.
`GET/POST /{index}/_field_caps` groups capabilities by type and applies the
`fields` selector from the URL or POST body. Indices without a matching
declaration can use cached VictoriaLogs fields, with `_time` surfaced as
`@timestamp` (`date`) and `_msg` as searchable `text`. The Kibana
**IS ONE OF** filter can match a phrase within an `_msg` value. Declare
`_msg` as `keyword` on a logical index to compare the entire message instead.

Type-aware translation supports scalar Boolean and numeric matches, text matches
and word wildcards, keyword ranges, and date range bounds with `format` and
`time_zone`. Store custom date fields in a consistently ordered ISO format in
UTC for VictoriaLogs comparisons.

### Security APIs (all stubbed)

| Method & path | Behavior |
|---|---|
| `GET /_security/_authenticate` | Returns a stubbed user so Kibana's auth probe succeeds. |
| `POST /_security/_has_privileges` | Returns all-true privileges so Kibana's UI is ungated. |

The adapter does not authenticate or authorize requests. Enforce access
control outside the adapter. `PROXY_TENANTS` routes requests by index name.
It does not grant or deny access to those names.

### Admin endpoints

| Method & path | Purpose |
|---|---|
| `GET /health` | Liveness probe. |
| `GET /health/ready` | Readiness probe (checks VictoriaLogs; 503 while draining or VL unreachable). |
| `GET /metrics` | Prometheus exposition. |
| `GET /_savedobjects/backup` | Consistent, restorable snapshot of the bbolt database. |
| `GET /openapi.yaml` | This OpenAPI specification. |

## Query DSL coverage

Supported query families:

- **Match-all / none:** `match_all`, `match_none` (short-circuits to empty).
- **Term-level:** `term`, `terms`, `range`, `exists`, `prefix`, `wildcard`,
  `regexp`, `fuzzy`.
- **Boolean:** `bool` with `must`, `filter`, `should`, and `must_not`.
  `minimum_should_match` accepts counts, percentages, and conditional rules.
  Without an explicit threshold, `should` requires a match when the bool has
  no `must` or `filter`. Intermediate thresholds that expand beyond 256 KiB
  of LogsQL return `unsupported_feature`.
- **Full-text:** `match`, `match_phrase`, `match_phrase_prefix`,
  `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string`.
- **Lucene string:** `query_string` (best-effort, field-aware).
- **Wrappers:** `constant_score`, `function_score`, `boosting`, `dis_max`
  (delegate to inner query; boost/scoring ignored).

`match_phrase` uses exact equality for keyword values. Fieldless `multi_match`
uses the declared `index.query.default_field` when set. Fuzzy matching uses a
regex approximation.

`_time` / `@timestamp` ranges are extracted to LogsQL `start` / `end` with ES
date-math (`now-15m`, `now-7d`, `now-1M`).

### Visual filters in Kibana

The **Add filter** editor creates Query DSL clauses independently of the KQL
input. For `_msg` discovered as `text`, a phrase can match within a longer
message. For `keyword`, the phrase matches the entire field value.

| Operator | Selection |
|---|---|
| **IS** | One phrase must match (`match_phrase`). |
| **IS NOT** | Excludes rows that match that phrase. Rows where the field is missing remain eligible. |
| **IS ONE OF** | At least one phrase from the list must match. A list with one value selects the same rows as **IS** with that value. |
| **IS NOT ONE OF** | Excludes rows that match any listed phrase. A list with one value selects the same rows as **IS NOT** with that value. Rows where the field is missing remain eligible. |
| **EXISTS** | The field has an indexed value, regardless of whether the value matches a phrase. |
| **DOES NOT EXIST** | The field has no indexed value. For explicit empty strings, see the [ingestion contract](#empty-keyword-strings). |

On the comparison fixture, a single Bootstrap phrase returns one row with
either **IS** or **IS ONE OF**. Adding the OOMKilled phrase to **IS ONE OF**
returns two rows. The corresponding negated filters leave four and three
rows. The same report covers positive and negative existence checks.
[Visual filter results](compatibility/archive/TEST-SPEC-STATUS.md#визуальные-фильтры-discover)

### Stream fields

With `PROXY_STREAM_FIELDS` set, the automatic mapping exposes each discovered
configured field, such as `app`, as a searchable and aggregatable `keyword`.
Discover can show **Top values** on the primary field. The automatic mapping
also exposes `app.keyword` for existing exact filters and aggregations, with no
`ignore_above` limit. A physical `app.keyword` has its own field definition
and values. Explicit mappings take priority, and searches with ambiguous field
definitions across selected indices use ordinary log filters.

A required positive exact condition on either automatic name uses a selector
such as `{app="KEK"}` for supported `term`, `match`, and `match_phrase` forms.
**IS ONE OF** and an OR of exact values on the same field can use one selector
such as `{app in ("KEK","API")}`. The adapter combines required selectors and
applies remaining filters to the selected streams. For example, adding
`_msg IS NOT "timeout"` keeps the stream restriction on `app`.

Mixed OR expressions run as one ordinary log filter, with exact comparisons
on configured keywords. Negative and existence checks, explicit empty values,
wildcards, prefixes, regexps, fuzzy queries, fieldless queries, and clauses
with nondefault matching semantics use regular translation. An independent
required exact condition can still narrow a query containing those clauses.

Previously saved searches that filter the primary field may return fewer
results because the inferred type changed from phrase matching to
case-sensitive whole-value matching. Enable this setting only when configured
fields already match their labels in `_stream` across matching records for the
full retention period, every source, and every tenant. [Setup](SETUP.md#stream-fields)

## Aggregation coverage

The planner validates aggregations before fetching hits and groups VictoriaLogs
queries by bucket path.

For an eligible Discover `_async_search` with `size: 0`, `track_total_hits: true`, and one native `@timestamp` histogram with `min_doc_count: 1`, the adapter uses the sum of bucket counts as the exact hit total. When the request requires an exact total and the histogram can discard matching events, the adapter counts the matches separately. [Verified query trace](compatibility/TEST-SPEC-STATUS.md#перехват-victorialogs)

Discover's top-level `sampler` supports leaf field statistics, including
`terms` and `value_count` for **Top values**. A sampler with just these two
aggregations on the same field computes both from one VictoriaLogs query.
`sample.doc_count` includes sampled rows without the field, while
`value_count` counts rows with a value. If the matching logs exceed
`shard_size`, the adapter samples the most recent events within the routed
backend. Elasticsearch sampling uses relevance per shard.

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

Date histograms honor fixed and calendar intervals, time zones, offsets,
common date formats, minimum counts, and extended bounds. Child metrics and
buckets require an `@timestamp` histogram whose bucket boundaries VictoriaLogs
can reproduce over the requested window. Histograms on custom date fields,
with a nonzero histogram `offset`, or with incompatible calendar or time zone
boundaries use raw date grouping. That path supports counts and supported
pipeline aggregations. Requests for child metrics or buckets on that path
return `unsupported_feature`. Date histograms are limited to 65,536 buckets.

Terms supports ordering by key, count, and a direct child metric. The adapter
uses all matching groups to compute `sum_other_doc_count`. With
`min_doc_count: 0`, the key universe comes from the routed VictoriaLogs tenant,
including keys outside the query's time window.

Leaf composite aggregations with terms sources expand JSON-encoded arrays,
deduplicate each document's keys, and page over the mapped key types with
`after_key`. The adapter reads distinct raw tuples from VictoriaLogs and keeps
the requested page of buckets. With VictoriaLogs' string storage, a literal
keyword in JSON array notation has the same representation as an array.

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
| Unsupported feature | 400 | `unsupported_feature` | The adapter has no translation for the ES query or aggregation. The WARN log records `kind` (`query` / `aggregation` / `pipeline-agg`), `feature`, and `reason`. The error increments `kibana_proxy_translation_errors_total{error_type="unsupported"}`. |
| Unsupported log page | 400 | `unsupported_feature` | The requested hit ordering, offset, or collapse cannot use bounded timestamp paging. |
| Parse / malformed body | 400 | `status_exception` | JSON or NDJSON body failed to parse. Counted as `kibana_proxy_translation_errors_total{error_type="parse"}`. |
| Invalid search window or cursor | 400 | `illegal_argument_exception` | Invalid `from`, `size`, or `search_after`. |
| Invalid mapped field value | 400 | Type-specific, e.g. `number_format_exception` | The query value does not match the declared field type. |
| Backend failure | 502 | `status_exception` | VictoriaLogs error. Counted in `kibana_proxy_backend_errors_total`. |

### Structured unsupported-feature set

For the known query and aggregation features below, the adapter returns
`unsupported_feature`.

- **Queries:** `ids`, `intervals`, `terms_set`, `nested`, `has_child`,
  `has_parent`, `span_*`, `geo_*`, `more_like_this`, `script`, `script_score`,
  `percolate`, `distance_feature`, `rank_feature`, `pinned`, `knn`, `semantic`,
  `sparse_vector`, `text_expansion`, `weighted_tokens`.
- **Aggregations:** script pipelines (`bucket_script`, `bucket_selector`,
  `moving_fn`, `bucket_correlation`, `bucket_count_ks_test`),
  `significant_terms` / `significant_text`, `top_hits` (under date_histogram; top-level, terms- and histogram-nested are supported), `nested` /
  `reverse_nested` / `children` / `parent`, `geo_*`, `matrix_stats`,
  `string_stats`, `weighted_avg`, `median_absolute_deviation`, `t_test`, `rate`,
  `diversified_sampler` / `random_sampler`, `ip_prefix`,
  `time_series`, `variable_width_histogram`, `boxplot`, `scripted_metric`,
  `top_metrics`.

## `PROXY_ES_VERSION` pairing rules

Kibana checks the product and version reported by the adapter.
`PROXY_ES_VERSION` changes the version string in `GET /` and `/_nodes`.
Its default is `8.19.25`. Changing this setting does not implement APIs
from another Elasticsearch release.

| Kibana line | Status | Action |
|---|---|---|
| **8.19.25** | Tested profile | Use the default `PROXY_ES_VERSION`. |
| **Other 8.x** | Unverified on the current adapter | Run the comparison suite for the target version before relying on it. Historical 8.17 checks do not establish current compatibility. |
| **9.x** | Unverified | Requires validation of the startup, saved-object, and query contracts for that version. |
| **7.17.x** | Unsupported | The adapter lacks the 7.17 saved-object migration flow. |

Security, Detection Engine, Fleet, APM, ML, Alerting, and Upgrade Assistant
workflows are outside the adapter's supported scope.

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

`_time` is mapped to `@timestamp`. For ingestion that supplies a non-empty string
`_id`, the adapter uses it as the hit ID and removes it from `_source`. Other
hits have a generated ID. When requested, `rest_total_hits_as_int=true` returns
`hits.total` as an integer. The adapter obtains the matching count from the
ordered scan or a dedicated `stats count()` pipeline. Multi-level aggregation
trees are reassembled from the per-node stats results by
`response.FormatAggsMulti`. Only the Boolean `track_total_hits: false`
opts out of counting. Numeric caps are treated as requests for the exact
count.

### Empty keyword strings

VictoriaLogs drops empty strings from stored log rows. To preserve an explicit
empty string for Classic KQL, add the reserved `_kvl_empty_fields` array when
writing the log to VictoriaLogs. Its elements are the full field names whose
input values are exactly `""`. Use dotted paths for flattened fields. Omit the
array when there are no empty strings. Omit names for null and missing values,
the reserved array itself, and the timestamp, ID, and stream metadata fields.

```json
{"status":"","http.extension":"","_kvl_empty_fields":["status","http.extension"]}
```

The adapter uses the array for `exists` and exact empty-string filters,
restores the empty fields in `_source`, and hides the array from hit sources
and field capabilities. Declare a field in the logical mapping if it only
occurs with empty values. Rows previously ingested without this metadata
retain VictoriaLogs' original missing-field representation.
For fieldless searches over all stored values, use `index.query.default_field`
to limit the search to user fields when the array is present.

## References

- [openapi.yaml](openapi.yaml) — machine-readable endpoint reference (served at `GET /openapi.yaml`).
- [architecture.md](architecture.md) — system design and translation pipeline.
