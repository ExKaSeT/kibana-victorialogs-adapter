# Run the compatibility checks

[Acceptance criteria](KIBANA-8.19.25-TEST-SPEC.md) · [Latest results](TEST-SPEC-STATUS.md) · [Extended commands and case catalog](archive/TESTING.md)

Run from the repository root with Docker Compose. Use a fresh project for each independent run and take it down before starting the next one. The two comparison stacks share a project with separate networks and keep their ports inside Docker. Reports and failure traces remain under `var/compatibility/` after teardown.

## Local PR check

Run Go checks from a clean checkout or Git archive. An ignored directory containing a Go package can otherwise be picked up by `./...`.

```sh
go test -race ./...
go vet ./...
docker compose -p kvl-pr -f docker/docker-compose.compatibility.yml run -T --build --rm checks pr
docker compose -p kvl-pr -f docker/docker-compose.compatibility.yml down -v
```

`pr` compares `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` and `A3-AGG-CUMULATIVE-SUM` on both stacks. Run `case DASH-SAVED-SEARCH-STARTER` in a fresh project to verify the saved-search panel separately.

To record the build revision in reports, set these values in a clean checkout before starting Compose. In POSIX use `export COMPAT_ADAPTER_REVISION="$(git rev-parse HEAD)" COMPAT_ADAPTER_STATUS=clean`. In PowerShell use the following.

```powershell
$env:COMPAT_ADAPTER_REVISION = git rev-parse HEAD
$env:COMPAT_ADAPTER_STATUS = 'clean'
```

## Comparative runs

```sh
docker compose -p kvl-compat -f docker/docker-compose.compatibility.yml run -T --build --rm checks starter
docker compose -p kvl-compat -f docker/docker-compose.compatibility.yml down -v
```

Use `rest` for the shared REST cases or `case <ID>` for one case. `starter` covers the shared project. Run the isolated cases and profiles below separately for a release check. For `rest` or a standalone REST case, start `elasticsearch adapter` with `up -d --build` and add `--no-deps` to `run` to avoid starting Kibana.

| Separate run | How to run it |
|---|---|
| `P0-ES-MULTI` | Fresh base project with REST backends. Its final search spans all indices, so earlier fixtures change the expected result. |
| Dashboard panel time | Fresh base project, `case P1-DASH-PANEL-TIME`. |
| Discover filter editor and sidebar | Fresh projects per case for `DISC-FILTER-EDITOR-MESSAGES`, `DISC-SIDEBAR-MULTI-FIELD`, `DISC-SIDEBAR-INFERRED-MULTI-FIELD`. Add the traffic override for source-field and Top values assertions. |
| Stream fields | Add `docker/docker-compose.compatibility-stream-fields.yml` and the traffic override, run `case DISC-STREAM-FIELDS`. Run the companion REST, ingestion and performance checks as needed. [Commands](archive/TESTING.md#stream-fields-in-classic-discover) |
| Tenant routing | Add `docker/docker-compose.compatibility-multi-tenant.yml`, start REST backends and run `case TENANT-MSEARCH` or `multi-tenant`. [Commands](archive/TESTING.md#multi-tenant-checks) |
| Saved-object persistence | Run `node tests/compatibility/restart-stack.mjs`. It checks both phases with the same volumes and stops the project with volumes retained. [Script](../../tests/compatibility/restart-stack.mjs) |

Pass each override with another `-f` argument, using the same project and override list for startup, test and teardown. The traffic override is `docker/docker-compose.compatibility-traffic.yml`.

### Field-cache TTL for tests

Use the default field-cache TTL of `5m` for the first `pr` and `starter` runs. Fixtures that ingest new fields after the cache warms can time out while waiting for `_field_caps` to see them. The 9 December 2026 control run confirmed the following settings. [Control run results](TEST-SPEC-STATUS.md#контрольная-точка-9-декабря-2026-года)

| Cases | TTL and when to use it |
|---|---|
| `DISC-SIDEBAR-INFERRED-MULTI-FIELD` | Use `1s` from the first run in a fresh project. Keep the traffic override. |
| `DISC-KQL-BASIC`, `DISC-KQL-EXISTS`, `DISC-FILTER-EDITOR-MESSAGES`, `DISC-STREAM-FIELDS` | Use `1s` in fresh projects for targeted runs or to repeat a default-TTL `_field_caps` setup failure. Keep the stream-fields and traffic overrides for `DISC-STREAM-FIELDS`. |
| `P1-DASH-SEARCH-BY-VALUE` | Use `5m`, including a fresh-project retry of a UI timeout. |

Save the short-TTL override as `var/field-cache-test.compose.yml` and pass it as the final `-f` argument for both the test and teardown. Record the TTL for each run and retain the original result when retrying a failure.

```yaml
services:
  adapter:
    environment:
      PROXY_FIELD_CACHE_TTL: 1s
```

## Performance and focused checks

Run one Docker suite at a time. Stop its stack before starting a different suite.
Use `-p 1` for Go packages. Run the following sequences separately.

The deadline test counts browser batches, incoming async searches and downstream queries.
It injects a short timeout and a stalled response on a disposable network.
The candidate also runs an isolated CPU-bound synthetic histogram with the actual
30 s server cap and 45 s Kibana deadlines. The server has one CPU and receives
no timeout hint for this specific check. Allow for startup and an additional
10 s observation window. Never point this override at a shared backend.
For a control run use a separate project with the adapter image built from `a22b446`
and append `--baseline` to the Node command. The control expects four attempts.

```sh
docker compose -p kvl-deadlines -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-deadlines.yml build checks
docker compose -p kvl-deadlines -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-deadlines.yml up -d --build kibana-candidate
docker compose -p kvl-deadlines -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-deadlines.yml run -T --no-deps --rm --entrypoint node checks /tests/discover-deadlines.mjs
docker compose -p kvl-deadlines -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-deadlines.yml down
```

Check casing, exclusions and exact matches with the traffic proxy.

```sh
docker compose -p kvl-case -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml build checks
docker compose -p kvl-case -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml up -d --build adapter
docker compose -p kvl-case -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml run -T --no-deps --rm --entrypoint node checks /tests/discover-case-perf.mjs
docker compose -p kvl-case -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml down
```

For the filter benchmark use a fresh disposable project. The runner seeds a dedicated
tenant and refuses to reuse a nonempty dataset. Run from the repository root.

```sh
docker compose -p kvl-filter-perf -f docker/docker-compose.compatibility.yml build checks
docker compose -p kvl-filter-perf -f docker/docker-compose.compatibility.yml up -d victorialogs
docker compose -p kvl-filter-perf -f docker/docker-compose.compatibility.yml run -T --no-deps --rm --entrypoint node checks /tests/discover-filter-perf.mjs --repeat
docker compose -p kvl-filter-perf -f docker/docker-compose.compatibility.yml down
```

| Purpose | Existing runner and baseline |
|---|---|
| Discover first page and cursor, both directions | `discover-page-perf.mjs`, repeat with `--old-new`. Baseline `d1eb12a`. [Commands](archive/TESTING.md#discover-page-traffic) |
| Top values sampler | `discover-top-values-rest.mjs`, baseline `8f3c7a4`. [Control run and commands](archive/TEST-SPEC-STATUS.md#контрольный-прогон-8-декабря-2026-года) |
| Virtual `.keyword` translation | `keyword-rewrite-rest.mjs`, baseline `a963494`. Use `--rest-only` for a correctness replay after restarting the candidate. [Commands](archive/TESTING.md#virtual-keyword-fields-without-materialization) |
| Field-cache regression | `go test -race -v ./internal/proxy -run '^TestWarmSearchCompletesDuringFieldRefresh$' -count=1`. |

The baseline SHAs identify historical revisions. If a SHA is unavailable after a squash, rebuild from the corresponding saved `pages-baseline.tar`, `top-baseline.tar` or `keyword-baseline.tar` under `var/compatibility/control-1c6c910/`, or use the matching image from the control run. A fresh clone needs a copy of the archive or image when the historical SHA is unavailable. The journal records image IDs, arguments and overrides. [Run journal](../../var/compatibility/control-1c6c910/commands.jsonl)

## Optional suites

- [ES|QL profile](archive/TESTING.md#esql-profile) and [original Kibana FTR](archive/TESTING.md#run-the-original-kibana-discover-suite).
- [Single-stack smoke tests](archive/TESTING.md#run-the-single-stack-smoke-tests) for Go integration and a manual Kibana check.
- `npm ci --prefix tests/compatibility` followed by `node tests/compatibility/run.mjs inventory path/to/kibana path/to/elasticsearch` builds the inventory. It accepts pinned checkouts or source archives. An exit code of 1 can indicate open classification work. [Inventory inputs and artifacts](archive/TESTING.md#upstream-inventory)
