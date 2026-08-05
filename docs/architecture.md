---
title: "Kibana-VictoriaLogs Adapter — Architecture"
type: project-doc
status: current
last_checked: 2026-07-28
---

# Architecture

## System Overview

The Kibana-VictoriaLogs Adapter is a single-binary API gateway that lets Kibana use VictoriaLogs as its log backend. No Elasticsearch is required. Saved objects (dashboards, index patterns, saved searches) live behind a pluggable storage engine — an embedded BoltDB file by default, or an etcd cluster when multiple adapter replicas need shared state. Log queries are translated ES Query DSL → LogsQL (optionally routed to a VictoriaLogs tenant resolved from the index pattern) and forwarded to VictoriaLogs. ES cluster metadata is stubbed in-process so Kibana boots successfully. An optional per-client-IP rate limiter fronts every route.

```mermaid
graph LR
    KB[Kibana UI] -->|HTTP requests| RL[Rate limiter<br>per client IP, optional]
    RL --> RP[Adapter core]
    RP -->|/.kibana, /api/saved_objects| ENG[Storage engine]
    ENG --> BOLT[(BoltDB file)]
    ENG --> MEM[(memory)]
    ENG --> ETCD[(etcd cluster<br>HA replicas)]
    RP -->|/_search translated + tenant headers| VL[VictoriaLogs]
    RP -->|/_mapping, /_field_caps stubbed| KB
    RP -->|/_security stubbed| KB
    RP -->|/_savedobjects/backup snapshot| KB
```

## Component Breakdown

### Request Classifier

`PathClassifier` inspects URL path and HTTP method and maps each request to one of five route types:

```mermaid
flowchart TD
    REQ[Incoming HTTP Request] --> PATH{Inspect URL path}
    PATH -->|/.kibana*<br>/api/saved_objects/*| SO[BoltDB saved-object store]
    PATH -->|/_security/*| SEC[Security stub]
    PATH -->|POST */_search<br>POST */_msearch<br>POST */_search/scroll| QT[Query Translator → VictoriaLogs]
    PATH -->|/_cluster/health<br>/_nodes<br>/_mapping<br>/_field_caps<br>/_aliases<br>/_cat/indices<br>/_xpack<br>/_license<br>/_ml| META[Metadata stubs]
    PATH -->|everything else| D404[404 JSON]
```

### Request Orchestration

`internal/proxy` is the stateless orchestrator. `proxy.go` holds the classifier/dispatch core; the log-query path (`logquery.go`), NDJSON parsing (`ndjson.go`), HTTP/JSON writers (`httpwrite.go`), and metric helpers (`metrics.go`) are split into focused files. The proxy depends on VictoriaLogs only through the `LogQuerier` interface (dependency inversion), so the core stays decoupled from the concrete backend and is trivially testable. The request/translation path holds no state; the only stateful boundaries are the BoltDB store and the in-memory scroll store (see [Scalability](#scalability-considerations)).

### Saved-Object Store (pluggable engine)

`internal/savedobjects` implements the Elasticsearch-compatible saved-object API surface over a storage-engine seam (`Engine`: View/Update transactions over named buckets):

- Index admin: `HEAD`, `PUT`, `DELETE` index; `_mapping`, `_settings`
- CRUD: `_doc` get / create / update / delete
- Bulk: `_bulk` — index/create/update/delete ops
- Search: `_search` with `match_all`, `term`, `terms`, `ids`, `bool` queries, plus an in-process aggregation engine
- Scroll: `_search/scroll` with configurable TTL
- Aliases: `_aliases` GET/POST, `/_cat/indices`
- Migration v2 ops: clone/reindex/pit/tasks/write-block
- Backup: `GET /_savedobjects/backup` — consistent hot snapshot (bolt engine)

Engines (`store.backend` / `PROXY_STORE`):

| Engine | Use case | Notes |
|---|---|---|
| `bolt` (default) | Single replica | Embedded file at `PROXY_BOLT_PATH`; 5s open-lock timeout; snapshot backup supported |
| `memory` | Tests, demos | Ephemeral |
| `etcd` | HA, `replicas > 1` | Shared dataset via `PROXY_ETCD_ENDPOINTS`; cross-replica writes last-write-wins (ADR-013); back up with `etcdctl snapshot save` |

### Query Translator

Stateless translation engine converting ES Query DSL → LogsQL.

| ES Query Type | LogsQL Translation |
|---|---|
| `match_all` | `*` |
| `term` | `field:value` |
| `range` | `field:>=X AND field:<=Y` |
| `bool.must` / `bool.filter` | `query1 AND query2` |
| `bool.should` | `query1 OR query2` |
| `bool.must_not` | `NOT query1` |
| `query_string` (Lucene) | Best-effort, field-aware |
| `wildcard`, `prefix` | `field:value*` pattern |
| `exists` | `field:*` |
| `regexp` | `field:~"re"` |
| `fuzzy` | `field:~"value"` (regex-contains approximation) |
| Full-text (`match`, `match_phrase`, `match_phrase_prefix`, `match_bool_prefix`, `multi_match`, `combined_fields`, `simple_query_string`) | Phrase / token regex-contains (`field:~"..."`) with operator semantics |
| `terms` | `field:in(...)` |
| Wrappers (`constant_score`, `function_score`, `boosting`, `dis_max`) | Delegate to inner query (boost/scoring ignored) |

Unsupported query types (no LogsQL equivalent — `nested`, `has_child`/`has_parent`, `span_*`, `geo_*`, `knn`, `script`/`script_score`, `more_like_this`, etc.) are rejected with a typed `unsupported_feature` 400 rather than emulated. The full translated / structured-error matrix and the VictoriaLogs version it is pinned to live in [RFC.md](RFC.md#query-coverage).

**Aggregation planner:** `query.BuildAggPlan` turns the request's agg tree into one VL `stats` query per bucket node — grouped by the bucket path down to that node, carrying that node's metric children (`avg`, `sum`, `min`, `max`, `cardinality`→`count_uniq`, `value_count`, `percentiles`→`quantile`) as positional `__m<i>` columns. Queries with identical group sets merge; `terms`/`date_histogram`/`histogram` group tokens map to `field`, `_time:interval`, and `field:step`. `response.FormatAggsMulti` reassembles the ES aggregation tree from the per-node results (ADR-010).

**Translation Pipeline:**

```mermaid
flowchart LR
    JSON[ES Query DSL JSON] --> PARSE[Parse JSON Body]
    PARSE --> AST[Build Query AST]
    AST --> WALK[Walk AST Nodes]
    WALK --> CLASSIFY{Supported?}
    CLASSIFY -->|Yes| EMIT[Emit LogsQL Clause]
    CLASSIFY -->|No| ERR[Return Translation Error]
    EMIT --> COMBINE[Combine LogsQL Fragments]
    COMBINE --> LOGSQL[Final LogsQL Query String]
```

### Response Formatter

Converts VictoriaLogs NDJSON output to ES `_search` JSON Kibana expects:

- Wraps each log line in `{ _index, _id, _source }` hit structure
- Reports the exact matching total via a dedicated `stats count()` pipeline
- Assembles multi-level aggregation trees (buckets + metric values) from the per-node stats results
- Maps `_time` → `@timestamp`
- **Streams** plain searches whose `size` reaches `search.stream_threshold` (default 1000): hits are written to the wire one NDJSON line at a time, keeping adapter memory flat for large exports (ADR-008)

**VL → ES mapping example:**

```json
// VictoriaLogs response (NDJSON line)
{"_time":"2026-05-30T00:00:00Z","level":"info","message":"hello"}

// Translated to ES _search format
{
  "hits": {
    "total": {"value": 1, "relation": "eq"},
    "hits": [
      {
        "_index": "logs",
        "_id": "abc123",
        "_source": {
          "@timestamp": "2026-05-30T00:00:00Z",
          "level": "info",
          "message": "hello"
        }
      }
    ]
  }
}
```

### Metadata Stubs

`metadata.Registry` returns hardcoded ES-compatible responses for all Kibana startup probes:

| Endpoint | Stub Behavior |
|---|---|
| `/_cluster/health` | `green` single-node |
| `/_nodes` | Minimal node info |
| `/_mapping` | Field mappings from VL stream metadata (cached) |
| `/_field_caps` | Field capabilities from VL stream metadata (cached) |
| `/_aliases` | Configured alias-to-stream mappings |
| `/_cat/indices` | VL streams as pseudo-indices |
| `/_xpack` | Basic license, ML disabled |
| `/_license` | Basic license |
| `/_ml` | Empty defaults |

`metadata.SecurityHandler` stubs `/_security/_authenticate` and `/_security/_has_privileges` so Kibana auth probes always return success.

`FieldCache` (`internal/cache`) caches VL field metadata with a configurable TTL (default 60s) to avoid polling VL on every Kibana refresh.

## Data Flow

### Log Query Path

```mermaid
sequenceDiagram
    participant K as Kibana
    participant P as Adapter
    participant T as Translator
    participant VL as VictoriaLogs

    K->>P: POST /team1-*/_search<br>{"query":{...},"aggs":{...}}
    P->>P: Classify RouteLogQuery
    P->>P: Resolve tenant from index<br>(team1-* → AccountID/ProjectID)
    P->>T: Extract query body
    T->>T: Parse DSL → AST → LogsQL
    T-->>P: LogsQL string + time range
    P->>VL: hits query (limit = size, tenant headers)
    VL-->>P: NDJSON log lines
    P->>VL: stats count() (exact total)
    P->>VL: one stats query per agg bucket node
    P->>P: Format hits + assemble agg tree<br>(stream hits when size ≥ threshold)
    P-->>K: {"hits":{...},"aggregations":{...}}
```

### Saved-Object Path

```mermaid
sequenceDiagram
    participant K as Kibana
    participant P as Adapter
    participant B as BoltDB

    K->>P: PUT /.kibana/_doc/dashboard:abc<br>{"_source":{...}}
    P->>P: Classify RouteSavedObject
    P->>B: Put(index=".kibana", id="dashboard:abc", body)
    B-->>P: version=1
    P-->>K: {"result":"created","_version":1}
```

## Data Model

Three data shapes flow through the adapter. The ES-facing shape is what Kibana
sees; the LogsQL / NDJSON shape is what VictoriaLogs speaks; the saved-object
shape is what the embedded store persists.

```mermaid
flowchart LR
    subgraph ES[ES-facing - what Kibana sees]
        EREQ[/_search body<br>query + aggs + size/]
        ERESP[/_search response<br>hits + aggregations/]
        ESO[Saved object JSON<br>.kibana/_doc/id]
    end
    subgraph T[In-proxy]
        AST[Query AST]
        PLAN["Agg plan<br>one stats query per bucket"]
        SOENG[Storage engine<br>Engine: View/Update]
    end
    subgraph VL[VictoriaLogs-facing]
        LQ[/LogsQL query string<br>+ start/end + tenant headers/]
        LND[/NDJSON log lines<br>_time, fields/]
        SOKV[(KV: so!bucket!key<br>JSON value)]
    end
    EREQ --> AST --> LQ
    LQ --> VLNDX[VictoriaLogs]
    VLNDX --> LND --> ERESP
    EREQ --> PLAN --> LQ
    ESO --> SOENG --> SOKV
```

- **ES Query DSL body** → parsed into a `query` AST (`query/parser.go`) →
  translated to a **LogsQL query string** (`query/registry.go`), with
  `_time` / `@timestamp` ranges lifted to VL `start` / `end`.
- **Aggregations** → `BuildAggPlan` emits one VL `stats` query per bucket node
  (metric children as positional `__m<i>` columns); results are reassembled into
  the ES aggregation tree by `response.FormatAggsMulti`.
- **VictoriaLogs NDJSON** lines (`_time`, fields) → wrapped as ES `_search`
  hits (`_index` / `_id` / `_source`), with `_time` renamed `@timestamp` and the
  exact total recovered via a dedicated `stats count()` pipeline.
- **Saved objects** are opaque JSON documents keyed by `index` / `id`; the
  storage engine persists them under `so!<bucket>!<key>` (etcd) or in named
  BoltDB buckets. The engine seam (`Engine`: `View` / `Update`) keeps the
  handler logic identical across `bolt` / `memory` / `etcd`.

## Deployment Topologies

```mermaid
flowchart TB
    subgraph Single[Single-replica - bolt]
        K1[Kibana] --> LB1[Ingress / LB<br>authn + TLS] --> P1[Adapter<br>PROXY_STORE=bolt]
        P1 --> VL1[(VictoriaLogs)]
        P1 -.->|persistent volume| BD[(BoltDB file<br>savedobjects.db)]
    end
    subgraph HA[Multi-replica HA - etcd]
        K2[Kibana] --> LB2[Ingress / LB<br>authn + TLS + cluster limiter]
        LB2 --> P2A[Adapter replica 1]
        LB2 --> P2B[Adapter replica 2]
        P2A --> VL2[(VictoriaLogs)]
        P2B --> VL2
        P2A -.->|shared dataset| ETCD[(etcd cluster)]
        P2B -.->|shared dataset| ETCD
    end
```

The query / translation path is stateless and scales horizontally on either
topology. The **only stateful boundary** is the saved-object store: BoltDB is
single-writer (one replica); the etcd backend shares one dataset across replicas
(cross-replica writes are last-write-wins — ADR-013; optimistic compare-and-swap
is on the backlog). TLS is terminated at the ingress / LB; the adapter itself
speaks plain HTTP.

## Configuration Model

```yaml
# config.yaml (v2 structure)
listen:
  address: "0.0.0.0"
  port: 9200

backends:
  victorialogs:
    url: "http://victorialogs:9428"

savedobjects:
  bolt_path: "./var/savedobjects.db"
  scroll_ttl: 1m

field_cache:
  ttl: 60s
  max_entries: 1000

logging:
  level: info
  format: json

search:
  stream_threshold: 1000   # stream _search when size >= this; 0 disables

rate_limit:
  rps: 0                   # per-client-IP; 0 disables
  burst: 0                 # defaults to 2x rps

store:
  backend: bolt            # bolt | memory | etcd
  # etcd_endpoints: ["http://etcd:2379"]
  # etcd_dial_timeout: 5s

# tenants:                 # index-pattern → VictoriaLogs tenant (first match wins)
#   - index_pattern: "team1-*"
#     account_id: 1
#     project_id: 0
```

## Tech Stack

| Layer | Technology | Rationale |
|---|---|---|
| Gateway | Go (`net/http`) | High throughput, low latency |
| Router | `chi` v5 | Lightweight, idiomatic |
| Saved objects | Engine seam: BoltDB (`go.etcd.io/bbolt`) / memory / etcd (`go.etcd.io/etcd/client/v3`) | Embedded by default; shared etcd dataset for HA |
| Query translation | Custom AST parser + translator + agg planner | No library handles ES DSL → LogsQL |
| Rate limiting | `golang.org/x/time/rate` | Stdlib-adjacent token buckets |
| Metrics | Prometheus | Standard for infrastructure |
| Tracing | OTel OTLP/gRPC | Vendor-neutral |
| CI/CD | GitHub Actions | Standard for Go projects |

## Scalability Considerations

| Concern | Approach |
|---|---|
| Horizontal scaling | Bolt engine is single-writer → one replica. etcd engine (`PROXY_STORE=etcd`) shares saved objects across replicas; cross-replica writes are last-write-wins (ADR-013) |
| Large result sets | Streaming `_search` past `search.stream_threshold` keeps memory flat |
| Client storms | Per-IP token-bucket rate limiter (per replica) |
| Translation throughput | Stateless CPU-bound; benchmark target <5ms per query |
| VictoriaLogs capacity | Follow VictoriaMetrics sizing guides; per-team isolation via tenant routing |
| Field cache memory | Bounded by `max_entries` (field list capped on each refresh); TTL-driven refresh |

## Compatibility Matrix

| Kibana Feature | Support Level | Notes |
|---|---|---|
| Discover (log search) | Full | Core use case |
| Discover (field stats) | Partial | Basic field stats |
| Dashboard (time-series) | Full | `date_histogram` + metric sub-aggs |
| Dashboard (bar charts) | Full | `terms` + metric sub-aggs |
| Dashboard (pie charts) | Partial | Multi-level `terms` buckets work |
| Lens | Partial | Bucket + metric aggregations (avg/sum/min/max/cardinality/value_count/percentiles); conditional buckets (`filter`/`filters`/`range`/`date_range`/`ip_range`/`missing`/`rare_terms`), `composite` (+`after`), `multi_terms`, `auto_date_histogram`, `global`, and in-proxy pipeline aggregations (see [RFC.md](RFC.md#query-coverage) for the full matrix) |
| Canvas | Not supported | Custom ES queries |
| Alerting | Not supported | Requires full ES query support |
| Saved objects (CRUD) | Full | bolt / memory / etcd engines |
| Index patterns | Full | Backed by field cache from VictoriaLogs |
