---
title: "PRD — Kibana-VictoriaLogs Adapter"
type: project-doc
status: current
last_checked: 2026-07-31
---

# PRD — Kibana-VictoriaLogs Adapter

Kibana / OpenSearch-Dashboards-compatible API gateway with an embedded saved-object store and a VictoriaLogs log backend.

## Problem

Teams standardized on the Kibana / OpenSearch Dashboards UI want to stop running Elasticsearch / OpenSearch for logs and consolidate on VictoriaLogs (cost, operational simplicity, single VictoriaMetrics stack). The blocker is purely API-shaped: these UIs speak Elasticsearch Query DSL and depend on a broad ES cluster/security/saved-object surface, while VictoriaLogs speaks LogsQL. The adapter is the drop-in translation layer plus the missing non-query API surface that lets a stock Kibana boot with no Elasticsearch present.

## Adapter Placement

```mermaid
flowchart LR
    KB[Kibana / OpenSearch Dashboards] -->|ES Query DSL<br>saved objects<br>cluster + security probes| AD[Adapter<br>ES-compatible gateway]
    AD -->|ES DSL -> LogsQL<br>+ tenant headers| VL[(VictoriaLogs)]
    AD -->|saved objects CRUD| ENG[Storage engine]
    ENG --> BOLT[(BoltDB<br>single replica)]
    ENG --> MEM[(memory<br>tests)]
    ENG --> ETCD[(etcd<br>HA replicas)]
    AD -->|in-process stubs| KB
    classDef backend fill:#eef,stroke:#88a
    class VL,BOLT,MEM,ETCD backend
```

The adapter sits between the UI and VictoriaLogs: log queries are translated and
served from VictoriaLogs, saved objects are served from the embedded engine
(BoltDB / memory / etcd), and every other ES probe Kibana issues at boot is
answered by an in-process stub. No Elasticsearch / OpenSearch node is required.

## Users & Segments

| Segment | Need |
|---|---|
| Platform / observability teams | Keep Kibana / OpenSearch Dashboards as the UI; cut Elasticsearch cost and operational burden. |
| Multi-tenant platform operators | Per-team isolation in a shared VictoriaLogs deployment via index-pattern → tenant routing. |
| HA-conscious deployments | Multiple adapter replicas sharing saved objects (etcd backend) behind a load balancer. |

## Goals

- A stock Kibana boots standalone against the adapter and reaches `overall: available`, with Discover rendering VictoriaLogs documents and data views / Stack Management working.
- Faithful, documented translation of the ES Query DSL and aggregation catalog used by Discover / Dashboards / Lens to LogsQL — translated features are accurate; untranslatable features fail loudly with structured errors (no silent wrong data).
- Zero-Elasticsearch operation: query backend is VictoriaLogs; saved objects live in the adapter (BoltDB / memory / etcd).
- Horizontal scalability of the stateless query path and a clear HA story for saved objects.

## Non-Goals

- Full ES API fidelity for features with no LogsQL equivalent (Canvas, Alerting, ML, script-based queries/aggregations). These are rejected, not emulated.
- **ES|QL** — the piped query language (`FROM logs | …`) is a separate ES API (`/_query`), not the ES Query DSL this adapter translates.
- **Platform apps that need a full Elasticsearch** — Security / Detection Engine, Fleet / EPM, APM, and the Upgrade Assistant. These depend on ES indices/services a logs backend cannot provide; they fail loudly and Kibana stays `available`.
- Replacing the Kibana UI, or building a new UI.
- Deep verification against OpenSearch Dashboards (ES-compatible surface expected to overlap but not part of the support matrix).
- Implementing the Kibana 7.17 saved-object migration.

## Features

- Kibana / OpenSearch-Dashboards-compatible API gateway.
- Embedded saved-object store (BoltDB, in-memory, or etcd for HA).
- VictoriaLogs backend with per-index-pattern tenant routing.
- Streaming `_search`, metric + multi-level aggregations (Lens), full-text query family.
- Zero-downtime saved-object backup endpoint.
- Per-IP rate limiting; configurable reported ES version; served OpenAPI spec; structured `unsupported_feature` errors.

## Supported API Surface

The `PathClassifier` maps each request to one of five routes. This is the product surface — everything outside it returns 404.

| Route | Trigger | Backend |
|---|---|---|
| Saved objects | `/.kibana*`, `/api/saved_objects/*`, SO/migration ops (`/_alias*`, `/_pit`, `/_reindex`, `/_tasks*`, `/_mget`, root `POST /_search`, root `/_bulk`) | Saved-object engine (`bolt` / `memory` / `etcd`) |
| Security | `/_security/*` | Security stub (auth probes always succeed) |
| Log query | `POST <index>/_search`, `*/_msearch`, `*/_async_search`, `*/_search/scroll`; `GET/DELETE /_async_search/*` | VictoriaLogs (ES DSL → LogsQL) |
| Metadata | `/`, `/_cluster/*`, `/_nodes`, `/_xpack`, `/_license`, `/_ml`, `/_cat`, `/_resolve`, `/_stats`, index templates / data streams / ILM / SLM / snapshots, and `*/_field_caps`, `*/_stats`, `*/_mapping` | In-process ES-compatible stubs |
| Default | everything else | 404 JSON |

The full request/response contract is served at `GET /openapi.yaml` ([docs/openapi.yaml](openapi.yaml)).

## Limitations

- **Query/agg fidelity ceiling** — features with no LogsQL equivalent are rejected as `unsupported_feature`; see the matrix in [RFC.md](RFC.md#query-coverage).
- **VictoriaLogs version coupling** — the structured-error set is pinned to VL v1.52.0 (2026-07-23 spike); a VL upgrade can unlock features and should trigger a re-spike.
- **Kibana version pairing** — Kibana major must match `PROXY_ES_VERSION` major; Kibana minor must be ≥ reported ES minor. 7.17 is unsupported (its saved-object migration is not implemented).
- **Saved objects** — BoltDB is single-writer (one replica); etcd is last-write-wins (no compare-and-swap yet).
- **TLS** — terminated at the ingress/LB, not in the adapter today.
- **Known Kibana UX gaps** (validated 2026-07-31; see the [Kibana Feature Compatibility](RFC.md#kibana-feature-compatibility) matrix) — ES|QL (`/_query`) and Discover field-value autocomplete (`suggestions/values/*`) are not translated; Index Management's list API and a few cosmetic stubs (`user_profile`, plugin index creation) are absent. Tracked as in-scope backlog in [roadmap.md](roadmap.md).

## Success Metrics

These are measurable from the running system or the repo's own verification records, not targets invented for this document:

- **Kibana boot:** a fresh Kibana 8.17 reaches `overall: available` with 196/196 plugins enabled (verified; recorded in [roadmap.md](roadmap.md)).
- **Kibana feature validation:** a stock Kibana 8.17 was driven end to end (2026-07-31); the full log-analytics surface — Discover (docs, KQL/Lucene, filters, columns, document expand, Inspect, save/share, time picker, histogram), Lens / Dashboards / Visualize, Data Views, Saved Objects, Dev Tools — works against VictoriaLogs. Discovered gaps are enumerated in the [RFC compatibility matrix](RFC.md#kibana-feature-compatibility).
- **Translation coverage:** the translator handles the full Kibana Discover / Dashboards / Lens query + aggregation catalog; coverage is enumerated (translated / approximation / structured-error) in [RFC.md](RFC.md#query-coverage) — every untranslatable feature is accounted for, none silently dropped.
- **Translation overhead:** stateless CPU-bound target <5 ms per query (`translation_duration_seconds`).
- **Operability:** Prometheus metrics, health endpoints, OTel tracing, and a zero-downtime backup endpoint are available (`/metrics`, `/health`, `/health/ready`, `GET /_savedobjects/backup`).
- **HA option:** multi-replica saved objects available via the etcd backend (`PROXY_STORE=etcd`).

## References

- [Architecture](architecture.md) — full system design, data flows, scalability.
- [RFC](RFC.md) — alternatives, query/agg coverage matrix, Kibana version support, NFRs.
- [Roadmap](roadmap.md) — features and backlog.
