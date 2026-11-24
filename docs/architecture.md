# Architecture

Kibana talks to the adapter using Elasticsearch APIs. The adapter stores saved objects and logical index metadata in bbolt and queries one VictoriaLogs endpoint for logs. Ingest sends logs directly to VictoriaLogs.

```mermaid
flowchart LR
    Kibana -->|Elasticsearch API| Adapter
    Adapter -->|Saved objects and mappings| Bolt[(bbolt)]
    Adapter -->|LogsQL| VL[(VictoriaLogs)]
    Collector -->|Ingest| VL
```

## Request flow

1. `cmd/proxy/main.go` wires the HTTP router. `internal/proxy` routes indexed searches, root saved-object operations, metadata and security probes. It also serves health, metrics, backup and OpenAPI endpoints.
2. Kibana translates Classic KQL to Elasticsearch Query DSL. `internal/query` parses that DSL, extracts time bounds and translates it to LogsQL. `internal/tenant` resolves the index pattern and `internal/backend` sends tenant headers to VictoriaLogs. Each `_msearch` item resolves its route independently.
3. `internal/proxy` executes search and aggregation plans, applying buffered ordering and paging when needed. `internal/response` formats Elasticsearch-shaped hits and rebuilds aggregation trees. Eligible plain searches stream hits as one JSON response.
4. `internal/metadata` serves declared logical mappings, fallback field discovery and compatibility responses. Search uses the same field definitions as discovery, including virtual `.keyword` subfields. Security probes return synthetic identity and privileges. The reverse proxy enforces user access.

## State and extension points

- `internal/savedobjects` owns the bbolt transactions for saved objects, aliases, logical index metadata and startup migrations. One adapter process owns each database file. Opening a locked database times out after five seconds. A backup captures the bbolt state while the service is running.
- Scroll contexts and the field discovery cache are process-local. They are recreated after restart. Large ordered searches may buffer matching rows in memory.
- Extend Query DSL in `internal/query` through the handler registry. `BuildAggPlan` prepares bucket and metric queries. `response.FormatAggsMulti` assembles the aggregation tree and applies pipeline calculations.
- Configuration comes from environment variables. Operational endpoints and storage setup are documented in [Setup](SETUP.md). Query behavior and limitations are documented in [API](API.md).
