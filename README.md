# kibana-victorialogs-adapter

A Go service that lets Kibana query VictoriaLogs. It translates the Elasticsearch Query DSL used by Classic Discover into LogsQL and stores dashboards, data views, and other saved objects in a local bbolt file. A deployment consists of Kibana, the adapter, and VictoriaLogs.

## Tested versions

| Component | Version | Role in validation |
|---|---|---|
| Kibana | **8.19.25** | Same version on both comparison stacks |
| Elasticsearch | **8.19.25** | Reference backend for comparison |
| VictoriaLogs | **v1.54.0** | Log backend behind the adapter |

The adapter advertises Elasticsearch 8.19.25 by default. The latest control run covers Classic Discover with KQL, saved-search Dashboard panels and saved-object persistence after backend replacement. The results record the tested build and the equivalent published revision. [Comparison images](docker/docker-compose.compatibility.yml) · [Control run results](docs/compatibility/TEST-SPEC-STATUS.md#контрольная-точка-9-декабря-2026-года)

## Compatibility

| Area | Verified behavior and limits |
|---|---|
| Classic Discover with KQL | Data views, KQL, visual filters, Top values, time windows, histograms, `@timestamp` sorting in both directions, local pagination and server-side **Load more**. Hit requests that require unsupported sorting, offset or collapse return HTTP 400. [Search behavior](docs/API.md#search-apis) |
| Dashboards and Lens | The tested scenarios cover opening and reopening saved-search panels, filtering, empty panels, **Open in Discover**, editing treemap and pie, and panel-local time ranges. Aggregation support varies by operation and nesting. |
| Saved objects | A restart using the same bbolt volume preserves the tested dashboard, search, and data view. Upgrades from older Kibana versions need separate validation. |
| Tenants | A single VictoriaLogs endpoint can serve several logical tenants selected by configured index patterns. Separate searches and per-item `_msearch` routing were verified. Enforce access to tenant routes at the ingress. |
| ES\|QL and other modes | ES\|QL is separate from Classic KQL. The adapter implements a subset and the comparative REST and UI cases still have gaps. Lucene parity, other Kibana versions, and OpenSearch Dashboards are outside the verified release profile. Elasticsearch `nested` queries return an explicit unsupported error. |

Send log ingestion directly to VictoriaLogs. The adapter serves Elasticsearch compatibility responses for Kibana, including security probes. Use a reverse proxy to enforce authentication, authorization and TLS for shared deployments.

## Run with Docker

From the repository root, build the image and create a volume for saved objects. The example assumes an existing VictoriaLogs instance is reachable from the container on port 9428 of the Docker host. Set `PROXY_VL_URL` to the URL of your instance.

```sh
docker build -t kibana-victorialogs-adapter .
docker volume create adapter-data
docker network create adapter-net
docker run -d --name kibana-victorialogs-adapter \
  --network adapter-net \
  --add-host host.docker.internal:host-gateway \
  -p 127.0.0.1:9200:9200 \
  -e PROXY_VL_URL=http://host.docker.internal:9428 \
  -e GOMEMLIMIT=1GiB \
  --mount type=volume,source=adapter-data,target=/data \
  kibana-victorialogs-adapter
curl --fail http://127.0.0.1:9200/health/ready
```

Readiness returns HTTP 200 when the adapter can reach VictoriaLogs. Run Kibana on the same network for a local check. The example disables authentication and binds Kibana to loopback.

```sh
docker run -d --name adapter-kibana \
  --network adapter-net \
  -p 127.0.0.1:5601:5601 \
  -e 'ELASTICSEARCH_HOSTS=["http://kibana-victorialogs-adapter:9200"]' \
  -e XPACK_SECURITY_ENABLED=false \
  docker.elastic.co/kibana/kibana:8.19.25
```

In Kibana, create a data view such as `logs*` with time field `@timestamp`, then open Discover. [Open Kibana](http://127.0.0.1:5601)

The adapter image runs as UID/GID `1001:1001` and opens `/data/savedobjects.db`. Reuse the same volume when replacing the container. For an existing database or a bind mount, see [Setup](docs/SETUP.md#persistent-storage).

## Optional configuration

- **`PROXY_STREAM_FIELDS`** enables stream selectors for eligible exact filters on existing VictoriaLogs stream labels. A typical value is `container.labels.sage_env,app,container.name,host.name`. Enable it after checking that those labels also match in retained historical logs. [Enable stream fields](docs/SETUP.md#stream-fields) · [Supported filters](docs/API.md#stream-fields)
- **`PROXY_FIELD_CACHE_TTL`** defaults to `5m`. The first request after expiry starts a background refresh and uses the previous field list. [Field discovery cache](docs/SETUP.md#field-discovery-cache)

See the [environment example](.env.example) and [full configuration reference](docs/SETUP.md#configuration) for the other settings, including tenant routing and VictoriaLogs stream fields.

## Reference

- [Configuration and operations](docs/SETUP.md)
- [API, query coverage and limitations](docs/API.md)
- [Architecture](docs/architecture.md)
- [Security](SECURITY.md) and [contributor checks](CONTRIBUTING.md)
