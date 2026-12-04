# Reproduce adapter validation

> Архив до сокращения документации. Текущие требования, команды и результаты приведены в [актуальной спеке](../KIBANA-8.19.25-TEST-SPEC.md), [руководстве](../TESTING.md) и [статусе](../TEST-SPEC-STATUS.md).

## Compare Kibana 8.19.25 with Elasticsearch

See the [test specification](KIBANA-8.19.25-TEST-SPEC.md) for requirements and the [specification status](TEST-SPEC-STATUS.md) for executed checks, evidence and remaining scope.

The starter suite uses two Kibana instances in a disposable Compose project, with separate networks for Elasticsearch and the adapter with VictoriaLogs. The runner connects to both networks. All service ports stay inside Docker. Run from the repository root in PowerShell or a POSIX shell. Choose a fresh project name for each independent run.

**Local Docker memory limit.** Run one test Compose project at a time, with one check running in that project. Run compatible cases sequentially on the same stack. Bring that stack down before starting a fresh project or switching to the multi-tenant profile.

```sh
docker compose -p kvl-compat -f docker/docker-compose.compatibility.yml run -T --build --rm checks
```

Docker Compose downloads the test images and installs the locked Playwright dependency when building the test runner for the first time. The existing adapter Dockerfile builds the candidate from the working tree.

| Case | Assertions |
|---|---|
| `DISC-KQL-STARTER` | Classic Discover with a data view, KQL and an absolute time window. Check the identity and order of matching rows using the four-event fixture. |
| `DASH-SAVED-SEARCH-STARTER` | Open a dashboard with a saved search panel. Check its rows with the same fixture and change to an empty time window. |
| `P0-DASH-DISC` | Create a dashboard from the listing and add the saved search from the library. Apply and remove the upstream `agent is Mozilla` filter and check row IDs and highlights after each completed panel search. Save the dashboard, enter view mode and open the exact saved search in Discover. |
| `P1-DASH-SEARCH-BY-VALUE` | Clone and unlink a saved-search panel, verify the library actions and exact rows, then save and reopen the unlinked panel. |
| `P1-DASH-LENS-BY-VALUE` | Declare `bytes: long` on both stands. Clone the library Lens metric, remove the original, and edit the remaining panel in Lens. Verify the panel count after switching to treemap and the partition chart after switching to pie. |
| `P1-DASH-PANEL-TIME` | Run in a fresh Compose project with `bytes: long` and `ip: ip` on both stands. Add and remove a panel-local Last 30 days range for by-value and by-reference Lens panels. Verify the badge after reopen, empty state, restored XY chart and one panel throughout. |
| `P0-DASH-FILTER` | Click the original pie sector `4886`, check the resulting filter and exact counts, save, and reopen the dashboard in a fresh tab without URL filters. The report includes the observed field capabilities for `bytes`. |
| `P0-DASH-TIME` | Use the Dashboard time picker to populate the original `memory` histogram pie with ten sectors. On a separate dashboard, move a saved search with twelve documents to the original January 2000 window and verify the no-results grid. |
| `DISC-KQL-COMPOSITION` | Submit the pinned AST expressions for grouping, precedence and field-scoped shorthand. Verify the visible totals and ordered event IDs. |
| `DISC-FILTER-EDITOR-MESSAGES` | Use Discover's **Add filter** for all six phrase and existence operators. Compare visible IDs and totals for long messages and an optional field. Run by case ID in a fresh project so the adapter discovers `_msg` without a declared mapping. |
| `DISC-SIDEBAR-MULTI-FIELD` | Open **Top values** for a declared text field with a keyword subfield. Compare percentages, exact IDs and DSL after **+ / −**, and exact KQL results for long ASCII and Unicode values. With traffic capture, check that **Top values** and the **+ / −** document filters query the source field directly. |
| `DISC-SIDEBAR-INFERRED-MULTI-FIELD` | Repeat the sidebar checks on the candidate without declaring a mapping. Verify that long values remain available through the generated `.keyword`. |
| `DISC-STREAM-FIELDS` | With the stream and traffic overrides, compare filter-editor operators, KQL, **Top values**, histogram and **Load more**. Verify that Top values uses the source field with the active stream selector. |
| `DISC-KQL-BASIC`, `DISC-KQL-MATCH`, `DISC-KQL-RANGE`, `DISC-KQL-EXISTS` | Replay distinct expressions from the pinned Elasticsearch KQL suites in Classic Discover. Reports contain actual field capabilities, outgoing Kibana requests, visible totals and ordered event IDs, with Classic-specific expectations recorded where needed. |
| `DISC-KQL-WILDCARDS`, `DISC-KQL-PRESENCE`, `DISC-KQL-METADATA`, `DISC-KQL-NESTED` | Exercise escaping, leading wildcard, dotted field presence, typed metadata and errors. Replay the actual reference `nested` DSL in the corresponding adapter `_msearch` item. |
| `ES-KQL-REST` | Replay 21 named Elasticsearch KQL tests with 78 search requests. Check the original totals, document IDs, and type and parse errors. This reference-only case exercises the Elasticsearch server-side `kql` query. |
| `DISC-TIME-INTERSECTION` | Set an absolute time window in the Discover picker. Verify inclusive boundaries and exact hits for coincident, overlapping and disjoint timestamp KQL ranges. |
| `DISC-TIME-RELATIVE` | Choose Last 15 minutes in Discover, check the stored formula and outgoing 15-minute UTC range, then intersect it with absolute timestamp KQL. Fixture events are several minutes from the moving boundaries. |
| `DISC-SORT-MIXED-DATES` | Replay the four upstream Kibana timestamps across `date` and `date_nanos` indices. Check their descending order, event IDs and nine fractional digits in Discover. |
| `ES-SORT-DATE-NANOS` | Port the upstream REST ascending and descending assertions and compare a secondary numeric sort key for tied timestamps. Keep 64-bit integer sort values exact in reports. |
| `P1-DISC-GRID` | Check six rows by default, save ten rows per page, and reopen the saved search. Verify exact page contents and the sample-size footer, and observe whether local paging sends another search. |
| `DISC-GRID-SIZE-OPTIONS` | Choose 500 rows in Discover and verify that the sampled results fit on one page and keep the sample-size footer. Check that Dashboard shows ten rows for a saved override and six for a search without an override. |
| `DISC-GRID-LOAD-MORE` | Distinguish local paging from the upstream Load more interaction. Check the last displayed sample's cursor, the new document request, and the two appended event IDs. |
| `DISC-GRID-LOAD-MORE-OLD-NEW` | Choose **Sort Old-New** in the timestamp column menu. Check the ascending request, exact IDs, local paging and **Load more**. The traffic override checks the page limit in VictoriaLogs. |
| `ES-PAGINATION-EXTENDED` | Check ordinary offsets, collapse with `from`, the upstream window-limit and negative-offset errors, and both exact numeric and formatted date cursors through the empty page. |
| `DISC-AGG-BREAKDOWN` | Choose `extension.raw`, check the four upstream legend labels in order, and filter to `png` from the legend. Compare exact results and the applied filter. |
| `A1-AGG-*`, `A2-AGG-*`, `A2-A3-AGG-TERMS-SUBAGG`, `A3-AGG-*` | Compare REST histogram keys and counts, terms ordering and min count, child metrics, filtered average, cumulative sum, derivative and the composite cursor using the upstream fixtures and expected values documented in each case. |
| `CLASSIC-HISTOGRAM` | Set an absolute range in Classic Discover and apply KQL to the grid sorted by timestamp. Click the middle minute bucket and verify the picker, outgoing UTC range, first displayed timestamp, bucket counts, total and ordered IDs across two local pages. An independent KQL control selects the same rows by event ID to exercise the click when the timestamp expression fails. |
| `P0-ES-PAGE` | Execute the four requests from Elasticsearch's `search with search_after parameter` YAML case. Check total, length, index, document ID, sort values and the terminal empty page. |
| `P0-ES-FIELDS` | Run the two pinned field capabilities requests and check typed capabilities, per-type index lists and filtering fields in the request body. |
| `P0-ES-BOOL` | Preserve the four searches and hit assertions from the pinned Java test of optional and unsatisfiable `should` clauses. |
| `P0-ES-TIME` | Search the original historical date field fixture with contradictory filters. Expect zero hits. |
| `TENANT-MSEARCH` | Requires the [multi-tenant override](#multi-tenant-checks). Compare exact event IDs and totals for individual searches and an A → B → A `_msearch` batch across two tenants of one VictoriaLogs instance. |

Pass the case ID to reproduce a single test. Remove the stack after the run.

```sh
docker compose -p kvl-compat -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-ES-PAGE
docker compose -p kvl-compat -f docker/docker-compose.compatibility.yml down -v
```

The second command removes the disposable stack's containers, networks and volumes. Reports and Playwright failure traces remain under `var/compatibility/`. Each report includes both sides' results, the pinned source references and a replay command. A failed assertion or unavailable required service yields a nonzero exit status. Browser traces capture browser traffic and UI actions.

Run the REST group in a project with just the backends. The `rest` mode covers all shared-project REST cases. Pass `case <ID>` to select one.

```sh
docker compose -p kvl-compat-rest -f docker/docker-compose.compatibility.yml up -d --build elasticsearch adapter
docker compose -p kvl-compat-rest -f docker/docker-compose.compatibility.yml run -T --no-deps --build --rm checks rest
docker compose -p kvl-compat-rest -f docker/docker-compose.compatibility.yml down -v
```

Run `P0-ES-MULTI` in a fresh project with just the backends. Its original final NDJSON header searches all indices. Keeping it in its own project preserves the expected four documents.

```sh
docker compose -p kvl-compat-multi -f docker/docker-compose.compatibility.yml up -d --build elasticsearch adapter
docker compose -p kvl-compat-multi -f docker/docker-compose.compatibility.yml run -T --no-deps --build --rm checks case P0-ES-MULTI
docker compose -p kvl-compat-multi -f docker/docker-compose.compatibility.yml down -v
```

The runner writes `coverage-report.md` and `coverage-report.json` to the same directory. See the [observed compatibility defects](compatibility-issues.md) for confirmed differences and replay commands. The [specification status](TEST-SPEC-STATUS.md) tracks the original Kibana FTR archive cases, complete Classic matrix, and inventory work.

### Upstream inventory

From the repository root, install the test runner dependencies and give it the two source trees pinned by the specification.

```sh
npm ci --prefix tests/compatibility
node tests/compatibility/run.mjs inventory path/to/kibana path/to/elasticsearch
```

The command accepts Git checkouts at the pinned revisions or the original gzip source archives with matching Git PAX commit metadata. Archive input requires Python 3. For Git checkouts, the runner reads tracked blobs at the pinned commits. Use trusted source archives. The archive reader confirms commit metadata and the root directory name. The catalog does not depend on extracted files or local edits in the checkouts.

The default output directory is `var/compatibility/inventory`. An optional positional argument sets a different output directory. Add `--junit path/to/reports` after the positional arguments to reconcile selected Elasticsearch registrations from Gradle XML reports in that directory.

- `upstream-inventory.jsonl` lists named cases, file-level setup and registrations, assertions, applicable rules, and candidate adapter tests.
- `inventory-summary.json` lists the formats found, probe results, unresolved registrations, and blocking gaps.
- `inventory-evidence.json` links the inventory to locally available adapter comparison reports. A source reference alone does not establish assertion coverage.

Exit code 1 indicates open inventory work, including in-scope assertions that still need classification. The initial catalog captures static registrations and reconciles Elasticsearch samples when JUnit is supplied. Parameterized and inherited registrations may need review. Further classification, reconciliation with Kibana runners, and the `full` mode are deferred.

### Multi-tenant checks

```sh
docker compose -p kvl-compat-tenants -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-multi-tenant.yml up -d --build elasticsearch adapter
docker compose -p kvl-compat-tenants -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-multi-tenant.yml run -T --no-deps --build --rm checks case TENANT-MSEARCH
docker compose -p kvl-compat-tenants -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-multi-tenant.yml down -v
```

The override sets `PROXY_TENANTS` to `compat-tenant-a=35:1,compat-tenant-b=35:2`. The commands above start the REST backends. Replace `case TENANT-MSEARCH` with `multi-tenant` to run the entire profile. The report compares both direct searches and all three batch items, with the default tenant seeded as a control.

### Discover page traffic

The optional traffic Compose file records requests and identity-encoded
response bytes between the candidate, the old adapter, and VictoriaLogs.
Build the old adapter from its committed source into a separate image.

```sh
mkdir -p var/discover-page-baseline
git archive --format=tar --output=var/discover-page-baseline/d1eb12a.tar d1eb12a
tar -xf var/discover-page-baseline/d1eb12a.tar -C var/discover-page-baseline
docker build -t kvl-adapter-baseline:d1eb12a var/discover-page-baseline

traffic() {
  docker compose -p kvl-discover-page-perf \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml "$@"
}
traffic build checks
traffic up -d adapter-baseline
# Expected to fail on the original unbounded row read.
traffic run -T --no-deps --rm --entrypoint node checks /tests/discover-page-perf.mjs --baseline-only
traffic up -d --build adapter
traffic run -T --no-deps --rm --entrypoint node checks /tests/discover-page-perf.mjs
traffic run -T --no-deps --rm --entrypoint node checks /tests/discover-page-perf.mjs --old-new
traffic stop adapter-baseline
traffic up -d kibana-reference kibana-candidate
traffic run -T --no-deps --rm checks case DISC-GRID-LOAD-MORE
traffic run -T --no-deps --rm checks case DISC-GRID-LOAD-MORE-OLD-NEW
traffic run -T --no-deps --rm checks case CLASSIC-HISTOGRAM
traffic down -v
```

The standalone benchmark compares two window sizes, exact totals and
histograms, native page sizes, and cursor traversal through equal timestamps.
The browser case captures VictoriaLogs traffic for the first page and for
Load more. Run one check at a time.

### Stream fields in Classic Discover

Run these checks in a fresh disposable project. The stream override sets
`PROXY_STREAM_FIELDS=container.labels.sage_env,app,container.name,host.name`.
The traffic override records the actual LogsQL requests and response sizes.

```sh
stream() {
  docker compose -p kvl-stream-fields \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml \
    -f docker/docker-compose.compatibility-stream-fields.yml "$@"
}
stream build checks
stream up -d --build elasticsearch adapter
stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest
stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --performance
COMPAT_BASELINE_IMAGE=kvl-stream-fields-adapter stream up -d adapter-baseline
stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --ingestion-contract
COMPAT_BASELINE_IMAGE=kvl-stream-fields-adapter stream stop adapter-baseline
stream up -d kibana-reference kibana-candidate
stream run -T --no-deps --rm checks case DISC-STREAM-FIELDS
stream down -v
```

The REST case compares Elasticsearch and the adapter using exact IDs, counts,
aggregation scope, batched requests, and timestamp cursors. The Classic
Discover case checks the main keyword field, the virtual alias, filter-editor
operators, sidebar actions, KQL, the histogram, and Load more. The traffic
checks capture direct source-field queries for **Top values** while preserving
the stream selector. The performance report compares exact IDs and
counts, processed blocks and rows, elapsed time, and returned rows. The
ingestion fixture runs the same adapter image with the setting enabled and
disabled to exercise the retention-wide stream-label requirement.

After bringing down the first project, repeat the adapter checks with the
multi-tenant override and a fresh project.

```sh
stream_tenants() {
  docker compose -p kvl-stream-tenants \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml \
    -f docker/docker-compose.compatibility-stream-fields.yml \
    -f docker/docker-compose.compatibility-multi-tenant.yml "$@"
}
stream_tenants build checks
stream_tenants up -d --build elasticsearch adapter
stream_tenants run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --tenants
stream_tenants run -T --no-deps --rm checks case TENANT-MSEARCH
stream_tenants down -v
```

Run `DISC-SIDEBAR-INFERRED-MULTI-FIELD`, `DISC-SIDEBAR-MULTI-FIELD`,
`CLASSIC-HISTOGRAM`, `DISC-GRID-LOAD-MORE`, and `DISC-GRID-LOAD-MORE-OLD-NEW`
without the stream override to reproduce their original expectations.
Run `pr` in a fresh default project so previously seeded index mappings cannot
affect the starter cases. Run `TENANT-MSEARCH` in the multi-tenant profile. See the [stream fields acceptance results](TEST-SPEC-STATUS.md#поля-стримов-в-discover-и-kql).

<a id="exact-filters-on-virtual-keyword-fields"></a>

### Virtual keyword fields without materialization

Use the [traffic override](#discover-page-traffic) to compare the adapter
against revision `a963494` on the same VictoriaLogs instance. Build the
baseline image from a clean archive and use a fresh Compose project.

```sh
mkdir -p var/keyword-rewrite-baseline/source
git archive --format=tar --output=var/keyword-rewrite-baseline/source.tar a963494
tar -xf var/keyword-rewrite-baseline/source.tar -C var/keyword-rewrite-baseline/source
docker build -t kvl-keyword-baseline:a963494 var/keyword-rewrite-baseline/source
export COMPAT_BASELINE_IMAGE=kvl-keyword-baseline:a963494
export COMPAT_BASELINE_REVISION=a963494

keyword() {
  docker compose -p kvl-keyword-rest \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml \
    -f docker/docker-compose.compatibility-stream-fields.yml "$@"
}
keyword build checks adapter
keyword up -d elasticsearch adapter adapter-baseline
keyword run -T --no-deps --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs
keyword restart adapter
keyword run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest
keyword down -v
```

The REST runner compares ordered IDs and totals with Elasticsearch for
long exact values, `exists`, wildcard, boolean combinations and empty
strings. It also checks field capabilities, physical dotted fields, mixed
mappings, and both `terms` and `value_count` under a stream selector.
The Go contract test reads a historical mapping from the store and checks
source-field filtering for a value above its original limit.

The benchmark captures the actual baseline and candidate LogsQL for one
wildcard filter and one terms aggregation on the same 16,384-event fixture.
It checks that both revisions return the same IDs, totals and ordered
buckets with counts. It replays each query once to warm up and then takes
five samples, alternating which revision goes first. The JSON report
contains each sample, the median and the candidate minus baseline difference
for `RowsProcessed`, `BytesReadTotal`, query duration and client elapsed
time. Pass `--rest-only` to skip the baseline adapter and measurement.

Once the REST project is down, use the traffic override for the sidebar
scenarios.

```sh
sidebar() {
  docker compose -p kvl-keyword-sidebar \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml "$@"
}
sidebar build checks adapter
sidebar up -d kibana-reference kibana-candidate
sidebar run -T --no-deps --rm checks case DISC-SIDEBAR-INFERRED-MULTI-FIELD
sidebar run -T --no-deps --rm checks case DISC-SIDEBAR-MULTI-FIELD
sidebar down -v
```

To exercise the shared filter editor, run `DISC-FILTER-EDITOR-MESSAGES`
in a fresh project so the candidate infers the `logs` mapping.

Run `DISC-STREAM-FIELDS` with both overrides as shown in
[Stream fields in Classic Discover](#stream-fields-in-classic-discover).
Use a fresh default project for [`pr`](#pull-request-checks).

### Pull request checks

```bash
go test ./... -race -cover
docker compose -p kvl-pr -f docker/docker-compose.compatibility.yml run -T --build --rm checks pr
```

Run these checks locally. The comparison covers Classic KQL with ordered event IDs, Discover pagination in an absolute window, and cumulative-sum buckets with exact document counts. Run the Dashboard saved-search comparison separately with `case DASH-SAVED-SEARCH-STARTER`. The runner writes reports under `var/compatibility/` even when a check fails.

### Saved objects after backend replacement

```bash
node tests/compatibility/restart-stack.mjs
```

The command creates a fresh Compose project and checks the dashboard, its saved search and data view before replacing Elasticsearch and the adapter. It retains both named data volumes, restarts Kibana, and checks the exported references and ordered event IDs again. The second phase only reads saved objects and logs. The project stops at the end and keeps its volumes for inspection. Both phases write reports under `var/compatibility/`.

### ES|QL profile

```bash
docker compose -p kvl-esql -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-esql.yml run -T --build --rm checks case P1-ESQL-FILTER
docker compose -p kvl-esql -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-esql.yml run -T --rm checks case P1-DISC-ESQL
docker compose -p kvl-esql -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-esql.yml run -T --rm checks case DISC-ESQL-PAGINATION
docker compose -p kvl-esql -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-esql.yml run -T --rm checks case DISC-ESQL-HISTOGRAM-TIME-PARAMS
docker compose -p kvl-esql -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-esql.yml down
```

Select these cases explicitly. The REST case preserves the upstream `SUM(value)` and adds an aliased control. The Discover case checks the count-by-country result, the histogram, the empty and restored ranges, and the four original parse errors. The pagination case checks five rows per page in Classic and compares all six ES|QL rows in both Discover and a saved dashboard panel, with no pagination buttons. The time-parameter case checks that an index with only `timestamp` has no histogram for a plain query and shows one when `?_tstart` and `?_tend` filter the custom date field.

The browser cases use the same explicit mappings on both stands. The override routes the flight index to its own VictoriaLogs tenant so its custom date field can be tested independently of documents with `@timestamp`.

### Run the original Kibana Discover suite

Use a Linux checkout at `3544eac4694b201b2dfb2ece54b8d28c08389679` with Node 24.22.1 and pnpm 12.4.2. Keep the full Git metadata. The bootstrap reads it and rejects native Windows.

```sh
node scripts/kbn bootstrap
node scripts/functional_tests --config src/platform/test/functional/apps/discover/group1/config.ts --grep 'discover test'
```

This selects the upstream Discover suite together with its shared setup and original archives. Check the report status before using native tests as evidence for the comparison.

## Run the single-stack smoke tests

Run from the repository root against a disposable Docker Compose project. The stack uses Kibana 8.19.25, VictoriaLogs v1.54.0, and an adapter image built from the working tree. It stores synthetic data and saved objects in test containers and volumes. Record `git rev-parse --short HEAD` and `git status --short` with the result.

## Run the automated checks

The runner needs Docker Compose and access to the test images and Go modules. Set unused loopback ports when other services already use the defaults.

```powershell
$env:MATRIX_VL_PORT = '19428'
$env:MATRIX_PROXY_PORT = '19200'
$env:MATRIX_KIBANA_PORT = '15601'
docker compose -p kvl-qa -f docker/docker-compose.kibana-matrix.yml up -d --build
docker compose -p kvl-qa -f docker/docker-compose.kibana-matrix.yml run --rm checks
```

In a POSIX shell, set the same values with `export MATRIX_VL_PORT=19428 MATRIX_PROXY_PORT=19200 MATRIX_KIBANA_PORT=15601` and run the same Docker commands. Choose a different `-p` name when an existing test stack owns that project.

The `checks` service verifies modules, runs vet and golangci-lint, and runs the Go unit and integration suites with the race detector and statement coverage. `TestKibanaStack` waits for Kibana, checks both advertised versions, and seeds one uniquely tagged dataset with an older log outside the query window. It asserts the matching documents, term bucket keys and histogram count through `_search` and `_msearch`. It also creates and reads a data view and a dashboard through Kibana. Fixture setup uses the data-view API's `override` option so the runner can repeat against the same disposable stack. Creating a second data view without the override warrants a separate scenario. The dashboard test uses the versioned 8.19.25 internal API used by Scout and covers saved-object round trips.

Confirm `TestKibanaStack`, `TestVictoriaLogs_EndToEnd` and `TestQueryCoverage` pass in the output. Inspect the test's failure or `docker compose -p kvl-qa -f docker/docker-compose.kibana-matrix.yml logs --tail 80` if a check fails. Use [Contributing](../../../CONTRIBUTING.md) for formatting and OpenAPI lint.

## Check Kibana in a browser

Use the last `kibanaqa…` identifier printed by `TestKibanaStack`. A subsequent run replaces the previous test data view. The following checks exercise the shipped Kibana UI.

1. Open http://127.0.0.1:15601/app/discover and select the data view named after that identifier. Set the time picker to the printed absolute UTC window and run the printed KQL filter. Expect two rows with `error_type` values `TimeoutException` and `SQLException`. The histogram should count two events. Expand a row and check its timestamp and fields.
2. Open the dashboard with the same identifier. Add a Lens count-over-time panel and a count by `error_type` panel on the test data view. Apply the same KQL filter and time window. Expect two events in the first panel and one in each error bucket in the second. Save and reopen the dashboard. Use **Inspect** to check the request and response if a panel differs.
3. Recreate the adapter and Kibana with the same test volume. Once Kibana is available, reopen the data view and dashboard and verify that their definitions survived. Keep the fixture’s absolute time window.

For step 3, keep the same project name and port environment:

```sh
docker compose -p kvl-qa -f docker/docker-compose.kibana-matrix.yml up -d --no-deps --force-recreate proxy kibana
```

At the end, remove the disposable stack and its fixtures:

```sh
docker compose -p kvl-qa -f docker/docker-compose.kibana-matrix.yml down -v
```

## Expand coverage

Use Kibana's upstream tests to choose scenarios. The v8.19.25 Discover FTR suite imports saved objects, loads Elasticsearch fixtures, sets an absolute time range, and verifies rows, counts, histogram interactions and saved searches. The active Dashboard time-picker suite verifies that panels update when the time range changes. Dashboard also has Scout tests built on Playwright, including Lens panels and the Dashboard API. [Discover FTR](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/test/functional/apps/discover/group1/_discover.ts) · [Dashboard time-picker FTR](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/test/functional/apps/dashboard/group3/dashboard_time_picker.ts) · [Dashboard Scout](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/plugins/shared/dashboard/test/scout/ui/parallel_tests/dashboard_lens_by_value.spec.ts)

The pinned embedding-render and options-list interaction suites are disabled by an outer `describe.skip`. Record them as upstream skips in the inventory. [Embeddable rendering](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/test/functional/apps/dashboard/group1/embeddable_rendering.ts) · [Options list](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/test/functional/apps/dashboard_elements/controls/options_list/options_list_dashboard_interaction.ts)

Define coverage against a versioned scenario list for the organization's Discover and Dashboard workflows.

| Layer | What to assert | Scenarios to add |
|---|---|---|
| Elasticsearch vs adapter contract | Send the same requests to Elasticsearch 8.19.25 and the adapter against equivalent synthetic events. Compare stable event IDs, order when requested, counts, aggregation keys and values, and applicable error types. Ignore volatile timings and backend-generated IDs. | Sort and page boundaries, boolean and overlapping time filters, mixed `_msearch` results, Lens bucket order, nested aggregations, unsupported query responses. |
| Discover in Playwright | Pin Kibana and the browser, prepare data views with API fixtures, use absolute time ranges and verify UI outcomes. | KQL and Lucene, filter pills, sorting, pagination, columns, document details, histogram clicks, empty/error states, saved search reopen, supported ES\|QL. |
| Dashboards in Playwright | Import saved-object fixtures and verify panel data or Inspect response, global and panel-local filters and durable settings. | Lens metric/table/time series, saved Discover panel, multi-panel update, controls, refresh, save/reopen, import/export and container restart. |
| Failures and versions | Rerun critical paths against fresh and existing database fixtures. Record known gaps with evidence. | VictoriaLogs outage/recovery, partial backend errors, upgrades from the deployed Kibana version, expected unsupported features. |

The Docker check currently covers the API rows described above. The browser sequence and the remaining contract cases are separate work. A successful HTTP status or a rendered panel alone is insufficient. Keep a failing or explicitly quarantined scenario for existing divergence, with the expected Elasticsearch result and the actual adapter result.

## Prompt for a new chat

> Read AGENTS.md and docs/compatibility/TESTING.md. Record HEAD and working-tree status. Run the automated checks in an isolated Docker project with unused loopback ports, then run the browser sequence on Kibana 8.19.25. Report each check as passed, failed or skipped, with the observed values and cleanup status. If a query result changed, rerun the same request and fixtures against the specified baseline commit before attributing the regression. Keep the test data and operations inside the disposable stack.
