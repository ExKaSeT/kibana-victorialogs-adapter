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
3. `internal/proxy` executes search and aggregation plans. Eligible time-sorted Discover pages use a bounded VictoriaLogs selection and resolve ties at the page boundary. Unsupported ordered hit requests fail before the adapter fetches log data. Eligible plain searches stream hits as one JSON response. `internal/response` formats hits and rebuilds aggregation trees. A compatible time histogram can supply the exact hit total, and eligible Top values buckets and value count come from a single VictoriaLogs sample.
4. `internal/metadata` serves declared logical mappings, fallback field discovery and compatibility responses. Search uses the same field definitions as discovery, including virtual `.keyword` subfields. Security probes return synthetic identity and privileges. The reverse proxy enforces user access.

### Stream selectors

`internal/metadata` marks discovered fields from `PROXY_STREAM_FIELDS` and their
virtual keyword subfields in the automatic schema. Search resolves each field
against all selected index definitions. Declared mappings and physical
subfields keep their own definitions.

The DSL translator applies virtual keyword filters to their mapped source
fields. The aggregation planner reads the same source columns and keeps the
requested bucket paths and metric names for response formatting. Log index
mapping writes reject `ignore_above`. The query path uses stored schemas
without evaluating historical limits.

`internal/query` extracts selectors from required exact comparisons in the
parsed DSL, including compatible groups of exact exclusions. The planner groups exact exclusions by mapped source and comparison type and orders independent conjunctions before rendering. It keeps nested groups and pipeline boundaries intact. Each aggregation request inherits the filter for its own scope.
`global` and zero-count term key discovery use the time window independently of
the search filter. Selectors stay in the initial LogsQL expression. Hits,
pagination, and counts use the same scoped filter. [Stream field rules](API.md#stream-fields)

The backend classifies known VictoriaLogs deadline diagnostics with a 250 ms and 2048-byte limit on HTTP 503 diagnostics. Search handlers return a terminal timeout for an execution deadline and stop dependent steps on count errors. Other upstream errors keep gateway status. Successful upstream responses retain the search context for their entire lifetime.

## State and extension points

- `internal/savedobjects` owns the bbolt transactions for saved objects, aliases, logical index metadata and startup migrations. One adapter process owns each database file. Opening a locked database times out after five seconds. A backup captures the bbolt state while the service is running.
- Log search results are prepared before the HTTP response is written, and backend response bodies are closed first.
- The field discovery cache is process-local. Parallel requests share the first field discovery load and wait using their own request contexts. The shared load has its own HTTP timeout. Once warm, the cache serves the last successful list while a single refresh runs after TTL expiry on demand. [Field cache configuration](SETUP.md#field-discovery-cache)
- Extend Query DSL in `internal/query` through the handler registry. `BuildAggPlan` prepares bucket and metric queries. `response.FormatAggsMulti` assembles the aggregation tree and applies pipeline calculations.
- Configuration comes from environment variables. Operational endpoints and storage setup are documented in [Setup](SETUP.md). Query behavior and limitations are documented in [API](API.md).
The request context enforces a shared deadline across field discovery waits,
sequential steps and body reads. Each upstream call receives the remaining time.
Search completion and each batch item are checked before returning success. For standalone
stream exclusion lists the page uses an equivalent row predicate, while
aggregate queries retain stream pruning.
Text words and phrases preserve the input case across hits, counts and
histograms. Exclusions use the same matcher before negation.
