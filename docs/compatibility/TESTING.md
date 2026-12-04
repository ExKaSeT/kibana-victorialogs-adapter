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

The default field-cache TTL is `5m`. Fixtures that upload fields after a cache warmup can time out before the next refresh. To test those fixtures with a shorter TTL, write this override under `var/` and add it as the final `-f` argument in a fresh test project. Report both the original outcome and the override result when retrying a failure.

```yaml
services:
  adapter:
    environment:
      PROXY_FIELD_CACHE_TTL: 1s
```

## Performance and focused checks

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
