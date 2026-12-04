# Running the adapter

For the Docker deployment, provide one VictoriaLogs URL that the adapter container can reach. See the [verified versions](../README.md#tested-versions) and [Docker quick start](../README.md#run-with-docker).

## Configuration

Pass settings with Docker's `-e` or `--env-file` options. See the [environment example](../.env.example).

| Variable | Default | Purpose |
|---|---|---|
| `GOMEMLIMIT` | Unset | Soft Go runtime memory limit. The launch examples set it to `1GiB`. |
| `PROXY_VL_URL` | `http://localhost:9428` | VictoriaLogs endpoint |
| `PROXY_ES_VERSION` | `8.19.25` | Elasticsearch version advertised to Kibana |
| `PROXY_BOLT_PATH` | `./var/savedobjects.db` | Database path. The Docker image uses `/data/savedobjects.db`. |
| `PROXY_LISTEN_ADDR`, `PROXY_PORT` | `0.0.0.0`, `9200` | Listener address and port |
| `PROXY_LOG_LEVEL`, `PROXY_LOG_FORMAT` | `info`, `json` | `debug`/`info`/`warn`/`error` and `json` or `text` |
| `PROXY_SCROLL_TTL` | `1m` | Scroll context TTL |
| `PROXY_FIELD_CACHE_TTL`, `PROXY_FIELD_CACHE_MAX` | `5m`, `1000` | Field discovery cache TTL and field-name limit |
| `PROXY_STREAM_THRESHOLD` | `1000` | Minimum requested size for eligible streaming searches. `0` disables streaming. |
| `PROXY_STREAM_FIELDS` | Unset | Comma-separated field names already stored as VictoriaLogs stream labels. Enables keyword discovery and exact stream filters. |
| `PROXY_TENANTS` | Unset | Optional index-pattern to tenant rules |

If you also set a Docker memory limit, leave headroom above `GOMEMLIMIT` for memory outside the Go runtime.

When upgrading from a YAML configuration, move the settings to environment variables and unset `PROXY_CONFIG`. Transfer the VictoriaLogs URL to `PROXY_VL_URL` and the database path inside the container to `PROXY_BOLT_PATH`. Use `PROXY_TENANTS` to transfer tenant rules. A nonempty `PROXY_CONFIG` prevents startup before the database opens.

Configure any required request limits at the reverse proxy and remove `PROXY_RATE_LIMIT_RPS` and `PROXY_RATE_LIMIT_BURST`. A nonempty value for either obsolete setting prevents startup.

If VictoriaLogs and Kibana are containers on a shared user-defined Docker network, join the adapter to that network with `--network`. Use the VictoriaLogs container's DNS name in `PROXY_VL_URL` and the adapter's DNS name in Kibana's `elasticsearch.hosts`.

For several logical tenants on that VictoriaLogs endpoint, set `PROXY_TENANTS` to a comma-separated list such as `team-a-*=1:10,team-b-*=2:20`. The first matching pattern sets `AccountID` and `ProjectID`. Unmatched requests use the default tenant. Tenant rules route data requests. Restrict which indices and routes callers may use at the reverse proxy. See [Security](../SECURITY.md).

The first request that needs field metadata waits for discovery across the full
VictoriaLogs retention period. After the TTL expires, the next request starts a
background refresh and continues with the last successful field list. New fields
become available after the refresh completes. Refresh failures keep the last
successful list and defer the next attempt for the shorter of 10 seconds and the TTL.

### Stream fields

Enable stream-field matching when the configured fields already appear with the same values in `_stream` for every matching record across the full retention period, all sources, and all tenants served by the adapter. The adapter reads the list at startup. It trims surrounding whitespace, deduplicates entries, and accepts dotted names. Empty entries, patterns, and reserved names fail startup.

```dotenv
PROXY_STREAM_FIELDS=container.labels.sage_env,app,container.name,host.name
```

For example, use the same list in the `query` section of your Vector Elasticsearch sink when ingesting into VictoriaLogs. [Vector sink configuration](https://docs.victoriametrics.com/victorialogs/data-ingestion/vector/#elasticsearch)

```yaml
query:
  _stream_fields: container.labels.sage_env,app,container.name,host.name
```

Before enabling the setting, check old time windows as well as current logs for each source and tenant. Compare IDs and counts from an exact log-field filter such as `app:="KEK"` and the matching selector `{app="KEK"}` in VictoriaLogs. The `stream_field_names` endpoint lists labels that occur in the selected results. It cannot verify coverage for all matching records. [VictoriaLogs query API](https://docs.victoriametrics.com/victorialogs/querying/#querying-stream-field-names)

In a tenant-routed deployment, automatic mapping uses the adapter’s default VictoriaLogs field cache. A field present only in a routed tenant follows ordinary translation when the cache has not discovered its name.

After restarting the adapter, refresh the Data View field list so Kibana sees the automatic `keyword` mapping. To disable the setting, remove the variable, restart the adapter, and refresh the field list again. [Search behavior](API.md#stream-fields)

## Persistent storage

Run one adapter per database. A fresh named volume mounted at `/data` inherits the directory ownership from the image. For a bind mount, grant UID/GID `1001:1001` write access to both the directory and the database file. Replace the README volume mount with the following argument, substituting your absolute host path.

```sh
--mount type=bind,source=/absolute/path/to/adapter-data,target=/data
```

To move an existing bbolt installation, stop the writer before copying the file or download a consistent snapshot with `GET /_savedobjects/backup`. The host default is `./var/savedobjects.db`. Put a copy of the database in the mounted directory before starting the new container. To use a different filename or mount point, set `PROXY_BOLT_PATH` to its container path. When the file is absent, bbolt creates a new database. The restart test verifies reopening existing saved objects with Kibana 8.19.25. Cross-version upgrades need separate validation on a copy of the database.

Legacy `PROXY_STORE=bolt` is accepted. Other nonempty `PROXY_STORE` values and any `PROXY_ETCD_ENDPOINTS` or `PROXY_ETCD_DIAL_TIMEOUT` setting prevent startup. If the previous deployment used another store, export saved objects from the old Kibana instance before switching and import them into the new instance.

## Operations

| Endpoint | Behavior |
|---|---|
| `GET /health` | Liveness |
| `GET /health/ready` | Returns 200 when VictoriaLogs responds, or 503 when draining or the backend is unavailable |
| `GET /metrics` | Prometheus exposition |
| `GET /_savedobjects/backup` | Consistent bbolt snapshot named `savedobjects.db` |
| `GET /openapi.yaml` | API contract |

For a backup from the README deployment, run `curl --fail -o savedobjects-backup.db http://127.0.0.1:9200/_savedobjects/backup`. To check a restore, mount a copy in a separate test container and read a known saved object.

## Kibana Discover

For Kibana running on the Docker host, set `elasticsearch.hosts: ["http://127.0.0.1:9200"]` with the README's port binding.

In Stack Management, create a data view for your log index pattern and select `@timestamp`. Open Discover in the data-view mode, select KQL, and choose a time range containing ingested logs. The adapter exposes VictoriaLogs `_time` as `@timestamp`. If rows are missing, check the time range, tenant rules, and backend connectivity.

Use a logical mapping when KQL or Lens needs explicit types such as `date`, `long`, or `double`. Dynamic field discovery primarily reports field names with fallback types. When you need to distinguish an explicit empty string from a missing field, include the reserved `_kvl_empty_fields` metadata at ingestion. See the [API reference](API.md) for mapping and ingest examples.

For network access across a trust boundary, configure TLS and authorization on the reverse proxy, including access to the backup endpoint. See [Security](../SECURITY.md).
