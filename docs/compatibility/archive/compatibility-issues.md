# Observed Kibana 8.19.25 compatibility defects

> Архив до сокращения документации. Текущие требования, команды и результаты приведены в [актуальной спеке](../KIBANA-8.19.25-TEST-SPEC.md), [руководстве](../TESTING.md) и [статусе](../TEST-SPEC-STATUS.md).

The first P0 pagination findings were reproduced on adapter revision `670dd192d07e904f7e17f14d311128f00855adbc` with the starter tests in the working tree. The original upstream case passed in the Elasticsearch Gradle runner at the pinned commit. The ported case also passed the original assertions for all four pages against the Elasticsearch 8.19.25 reference container. [Upstream search_after REST case](https://github.com/elastic/elasticsearch/blob/104cb8651ae63460f8147c582dcdbf5c38451712/rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/search/90_search_after.yml)

Run the case in a fresh disposable project. Bring it down before starting another Compose project. The JSON report includes each request and its comparison result.

```sh
docker compose -p kvl-compat-page -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-ES-PAGE
docker compose -p kvl-compat-page -f docker/docker-compose.compatibility.yml down -v
```

## P0-ES-PAGE-01 · Apply search_after and return sort values

**Fixed in the working tree based on `e612323`.** The adapter returns the ordered sort tuples and applies a strict cursor boundary. Discover reuses the adapter's last-hit tuple and appends `grid-02` and `grid-01` through Load more. See the [verification reports](TEST-SPEC-STATUS.md#повторная-проверка-после-исправления-пагинации).

The request sorts by descending `age`, then descending `id`, with a page size of one. Elasticsearch returns sort tuples `[24,172]`, `[18,42]`, and `[18,1]`. The request after the last tuple returns zero hits. The candidate repeats the same hit on all four pages and omits the `sort` field. Preserve the requested order, return the sort tuples, and use the cursor to advance to the next page.

`DISC-GRID-LOAD-MORE` on `e612323` confirms the effect in Kibana. After local paging, the last displayed event is `grid-03` on both stands. Elasticsearch gives it `sort: ["2026-01-04T00:00:03.000Z",2]`, which Kibana sends as `search_after` and appends `grid-02`, `grid-01`. The adapter omits `sort`, and Kibana hides Load more. The Playwright report and trace are in `var/compatibility/2026-11-23T18-17-22.037Z/`.

```sh
docker compose -p kvl-compat-load-more -f docker/docker-compose.compatibility.yml run -T --build --rm checks case DISC-GRID-LOAD-MORE
docker compose -p kvl-compat-load-more -f docker/docker-compose.compatibility.yml down -v
```

## P0-ES-PAGE-02 · Honor integer hit totals in log search

**Fixed in the working tree based on `e612323`.** All four P0 responses return integer `total=3`, including the terminal empty page.

Every request sends `rest_total_hits_as_int=true`. Elasticsearch returns the integer `3`. The candidate returns `{"value":3,"relation":"eq"}` on all four pages. Return the requested representation while keeping the original count on the empty page.

## P0-ES-PAGE-03 · Document log hit identity compatibility

**Fixed for explicitly supplied document IDs.** The adapter reads the VictoriaLogs `_id` metadata field and returns it as the hit ID. Rows without `_id` keep their generated IDs. The candidate fixture now supplies the same document IDs as the reference fixture. The original raw ID assertions remain in the test.

The source fixture indexes document IDs `172`, `42`, and `1` in Elasticsearch. The VictoriaLogs ingestion setup retains the original `id` field. The candidate instead reports a generated `_id`. Establish the ingestion and search contract for externally assigned IDs and preserve the raw `_id` assertion in this comparison.

The `P0-ES-PAGE` replay on `e612323` reproduced all three differences. The first three reference pages return sort tuples `[24,172]`, `[18,42]`, and `[18,1]`. The last page is empty. The adapter repeats the same generated `_id` on all four pages and returns the total as an object. The report is in `var/compatibility/2026-11-23T18-17-01.835Z/`.

## ES-SORT-DATE-NANOS-01 · Preserve nanosecond sort keys and numeric tie breaks

**Fixed in the working tree based on `e612323`.** All four queries return the original hit order and exact nanosecond sort tuples, including numeric tie breaks.

The ascending reference search sorts `first`, `tie`, `second`. Its first two tuples are `[1540815132123456789,1]` and `[1540815132123456789,3]`. The adapter omits `sort` on all four requests. The ascending two-document search still starts with `second`, as in the descending search. The `e612323` report with both directions and the tie break is in `var/compatibility/2026-11-23T18-16-42.442Z/`.

```sh
docker compose -p kvl-compat-nanos -f docker/docker-compose.compatibility.yml run -T --build --rm checks case ES-SORT-DATE-NANOS
docker compose -p kvl-compat-nanos -f docker/docker-compose.compatibility.yml down -v
```

## ES-PAGINATION-EXTENDED-01 · Apply offsets, cursor bounds and collapse

**Fixed in the working tree based on `e612323`.** All 17 queries match the reference, including formatted and numeric cursors, collapse, and the three HTTP 400 responses.

On `e612323`, all 17 reference requests meet their assertions. The candidate repeats the first hit for all tested offsets and both forms of the millisecond and nanosecond cursors. The report is in `var/compatibility/2026-11-23T18-17-07.698Z/`.

| Request | Elasticsearch | Adapter |
|---|---|---|
| `from: 1`, `size: 1` | `42` with sort `[18,42]` | `172` without sort |
| `from: 3`, `size: 1` | Empty page | `172` |
| Nanosecond `search_after: [1571646604828733000]` | `older` with sort `[1571617804828740000]` | `newer` without sort |
| Collapse by `numeric_group` with `from: 2` | One hit with group `[25]` | Six hits |
| Invalid page window and negative `from` in URL or body | HTTP 400 for each request | HTTP 200 for each request |

```sh
docker compose -p kvl-compat-offsets -f docker/docker-compose.compatibility.yml run -T --build --rm checks case ES-PAGINATION-EXTENDED
docker compose -p kvl-compat-offsets -f docker/docker-compose.compatibility.yml down -v
```

## DASH-SAVED-SEARCH-STARTER-01 · Return an empty hit array for a saved search panel

Fixed in the working tree based on `65a0ad7`. The empty buffered search now returns `hits.hits: []`. Both stands passed this case in a fresh project in `var/compatibility/2026-11-23T14-24-09.097Z/`.

Both stacks display `event-3` and `event-2` in the dashboard's initial window. For the window from `2000-01-01T00:00:00.000Z` through `2000-01-01T01:00:00.000Z`, the reference displays the no-results grid. The candidate responds to the panel's `/logs/_async_search` with HTTP 200 and `hits.hits: null`. Kibana displays `Cannot read properties of null (reading 'map')`. Return an empty hit array so the panel can render the no-results grid.

```sh
docker compose -p kvl-compat-dashboard -f docker/docker-compose.compatibility.yml run -T --build --rm checks case DASH-SAVED-SEARCH-STARTER
docker compose -p kvl-compat-dashboard -f docker/docker-compose.compatibility.yml down -v
```

## DASH-SAVED-SEARCH-STARTER-02 · Preserve the saved-search identity on a shared stack

Fixed in the working tree based on `1590de0`. The saved-object engine evaluates the quoted identity alternatives against the exact `_id` and `originId` values. The fixture also checks the destination returned by the import API. Both cases passed in sequence on the same stack in `var/compatibility/2026-11-23T14-58-18.674Z/` and `var/compatibility/2026-11-23T14-59-12.241Z/`.

After `P0-DASH-DISC`, importing `compat-saved-search` on the candidate reports `success: true` with `destinationId: compat-dashboard-discover-search`. The dashboard refers to `compat-saved-search`, and opening that panel fails with HTTP 404. The reference opens the intended search. The failure occurs before the panel executes a log query. The report and trace are in `var/compatibility/2026-11-23T14-21-07.066Z/`.

The same sequence on `1590de0` reproduced the wrong `destinationId` in `var/compatibility/2026-11-23T14-54-14.378Z/`. Kibana supplies a `simple_query_string` clause with quoted `_id` and `originId` alternatives. The saved-object engine discarded that clause while evaluating the Boolean query, so the type and namespace filters alone selected the earlier search.

```diff
- Elasticsearch: dashboard loads search/compat-saved-search
+ Adapter:       Saved object [search/compat-saved-search] not found
```

```sh
docker compose -p kvl-compat-dashboard-shared -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-DASH-DISC
docker compose -p kvl-compat-dashboard-shared -f docker/docker-compose.compatibility.yml run -T --rm checks case DASH-SAVED-SEARCH-STARTER
docker compose -p kvl-compat-dashboard-shared -f docker/docker-compose.compatibility.yml down -v
```

## TENANT-MSEARCH-01 · Use the tenant mapped to each NDJSON header

Fixed in the working tree based on `65a0ad7`. Each `_msearch` item resolves its own tenant, with the URL index as a fallback for an empty header. An item that combines indices from different tenants receives its own HTTP 400 status in the batch result. Both stands returned exact IDs and totals for the direct requests and the A → B → A batch in `var/compatibility/2026-11-23T14-32-27.566Z/`.

The two direct searches route to the intended tenants and return `tenant-a-event` and `tenant-b-event`. The batch sends the same query with headers A → B → A. It returns `default-tenant-decoy` for every item. The decoy is present only in the default VictoriaLogs tenant. This is an isolation defect for root `/_msearch`. Resolve and apply the tenant per item before executing its search.

The before and after reports for the Compose profile split are in `var/compatibility/2026-11-23T13-23-04.633Z/` and `var/compatibility/2026-11-23T13-29-20.288Z/`. Each item has `total: 1` on both stands.

```diff
- Elasticsearch batch: tenant-a-event, tenant-b-event, tenant-a-event
+ Adapter batch:       default-tenant-decoy, default-tenant-decoy, default-tenant-decoy
```

Replay `case TENANT-MSEARCH` in the isolated [multi-tenant profile](TESTING.md#multi-tenant-checks).

## P0-ES-MULTI-01 · Preserve index scope and independent errors in a search batch

**Fixed in the working tree based on `f6bcdef`.** The original five entries
match on both stands, including the missing-index error for `index_3`.
An empty search for a concrete tenant-routed target checks its declaration
and, if needed, looks for a retained row without the search filters.
Reports: `var/compatibility/2026-11-24T08-45-20.859Z/` for `P0-ES-MULTI`
and `var/compatibility/2026-11-24T08-45-59.490Z/` for `TENANT-MSEARCH`.

On clean `f6bcdef`, the four successful batch entries now match the reference in scope and integer total. The missing `index_3` still returns a successful empty result. The isolated report with the original NDJSON and full comparison is in `var/compatibility/2026-11-24T08-01-28.079Z/`.

```diff
- [2, 1, 1, index_not_found_exception (index_3), 4]
+ [2, 1, 1, 0, 4]
```

The original batch returns integer totals 2, 1, 1, an `index_not_found_exception` for `index_3`, then 4. The candidate returns total objects with values 2, 4, 2, 4, 4. Run this case in a fresh project because the final item deliberately searches all indices. [Isolated replay](TESTING.md#compare-kibana-81925-with-elasticsearch)

## P0-ES-FIELDS-01 · Preserve field types and request field selection

**Fixed in the working tree based on `df4b6dc`.** Field capabilities use the declared mappings, group concrete indices by type, and honor the URL and POST field selectors.

After the fixture appears in the adapter's field cache, the response lacks the conflicting `number.double` and `number.long` capabilities and uses `logs` where the reference associates types with `test1`, `test2`, and `test3`. The POST body `{"fields":["text"]}` still returns `keyword`. Preserve per-index type information and apply the requested field selection.

Reproduced on `df4b6dc`. The reference passes both requests. The adapter field-capabilities handler uses the global VictoriaLogs field cache. It ignores the requested indices, the GET and POST field selectors, and the logical index mappings that the search sorter uses. The full HTTP diff is in `var/compatibility/2026-11-23T19-54-21.368Z/coverage-report.json`.

```diff
- number.double.indices: ["test1", "test2"]
- number.long.indices: ["test3"]
- POST fields=["text"]: text.text is searchable, keyword absent
+ number.double and number.long absent
+ POST fields=["text"]: text.text absent, keyword present under logs
```

## DISC-SORT-MIXED-DATES-01 · Apply formatted ranges on custom date fields

**Fixed in the working tree based on `df4b6dc`.** The adapter accepts the picker range on the mapped `timestamp` field. Playwright verified the original order and all four nine-digit fractions.

Reproduced on `df4b6dc`. The reference advertises `timestamp` as `date` for `compat-mixed-dates-millis` and `date_nanos` for `compat-mixed-dates-nanos`. Discover shows IDs `2, 4, 3, 1` with fractional seconds `.124000000`, `.123498765`, `.123456789`, and `.123000000`. The candidate advertises `timestamp` as `keyword`. Its picker-generated range includes `format`, which the generic range translator rejects with HTTP 400 and `unsupported range operator: format`. The UI cannot reach the sort and display assertions. The report and Playwright trace are in `var/compatibility/2026-11-23T19-53-42.374Z/`.

Replay the field and KQL cases sequentially in one disposable Compose project.

```sh
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml up -d --build kibana-reference kibana-candidate
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml build checks
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case DISC-SORT-MIXED-DATES
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case P0-ES-FIELDS
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case DISC-KQL-METADATA
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case DISC-KQL-MATCH
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case DISC-KQL-RANGE
docker compose -p kvl-field-replay -f docker/docker-compose.compatibility.yml down -v
```

## DISC-KQL-METADATA-01 · Expose typed fields to Classic KQL

**Fixed in the working tree based on `df4b6dc`.** Classic sees the declared types, emits boolean `match`, and receives a typed HTTP 400 for invalid numeric input.

Reproduced on `df4b6dc` with `case DISC-KQL-METADATA`. The reference exposes `active` as `boolean`, `score` as `long`, and `variant` as both types. The candidate exposes all three as `keyword`. For `active:false`, both stands return `boolean-low`, `numeric-one` using the DSL shown below. For `score > 2`, both send `{"range":{"score":{"gt":"2"}}}` and return `boolean-high`, `numeric-ten`. For `score:nope`, the reference returns a typed HTTP 400 and the candidate displays zero results. The malformed KQL expression remains a UI error on both stands. The report with requests and the Playwright trace are in `var/compatibility/2026-11-23T19-55-10.186Z/`.

```diff
- active:false → {"match":{"active":false}}
- score:nope → {"match":{"score":"nope"}} → HTTP 400
+ active:false → {"term":{"active":{"value":false}}}
+ score:nope → {"term":{"score":{"value":"nope"}}} → total=0
```

## DISC-KQL-MATCH-01 · Preserve typed KQL equality and wildcard behavior

**Fixed in the working tree based on `df4b6dc`.** All 23 original checks pass, including both text wildcard cases, the keyword wildcard with spaces, and the numeric and date errors.

Reproduced on `df4b6dc` with `case DISC-KQL-MATCH`. For `text_field: Bar`, the reference emits `match` against the mapped text field and returns `doc-1`. The candidate emits `term` against the same field declared as `keyword` and returns zero hits. For `integer_field: foo`, the reference emits `match` and returns HTTP 400 with a numeric conversion error. The candidate emits `term` and returns zero hits. For `text_field: bar*` both return `doc-1`, but the reference emits `query_string` and the candidate emits `wildcard`. See `var/compatibility/2026-11-23T19-56-35.423Z/coverage-report.json`.

```diff
- text_field: Bar → match → ["doc-1"]
- integer_field: foo → match → HTTP 400
+ text_field: Bar → term → []
+ integer_field: foo → term → []
```

The fixture now supplies Elasticsearch's original document IDs to VictoriaLogs. This changes exactly one check on the candidate, `_id:doc-1`, from zero hits to one hit with the original ID. Eleven of the 23 checks still differ. See `var/compatibility/2026-11-23T20-02-52.791Z/coverage-report.json`.

## DISC-KQL-RANGE-01 · Preserve date boundaries, keyword ordering, and typed range errors

**Fixed in the working tree based on `df4b6dc`.** All 27 original checks pass. Custom date comparisons use chronologically ordered UTC strings in VictoriaLogs.

Reproduced on `df4b6dc` with `case DISC-KQL-RANGE`. The date comparison on the reference includes `time_zone: Africa/Abidjan` because Kibana sees a date field. The candidate omits it. Both stands emit identical DSL for the keyword comparison and the invalid integer boundary, which isolates those failures to backend range handling. See `var/compatibility/2026-11-23T19-59-14.886Z/coverage-report.json`.

```diff
- date_field > 2010-03-06 → ["doc-42"]
- keyword_field < foo baz → ["doc-1"]
- integer_field < foo → HTTP 400
+ date_field > 2010-03-06 → ["doc-42", "doc-1"]
+ keyword_field < foo baz → []
+ integer_field < foo → ["doc-42", "doc-1"]
```

## P0-ES-BOOL-01 · Enforce minimum_should_match

**Fixed in the working tree based on `f6bcdef`.** The four original requests
match on both stands. The totals are `[1,0,1,0]`, with `_id=1` on both
positive requests. Optional clauses remain optional alongside required
clauses unless the query specifies a threshold. The report is in
`var/compatibility/2026-11-24T08-48-58.039Z/`.

On `f6bcdef` with the original document IDs supplied in the candidate fixture, the two positive responses have the expected `_id=1`. The two negative requests still return one hit. The unchanged source array and comparison are in `var/compatibility/2026-11-24T08-02-17.332Z/`.

```diff
- totals: [1, 0, 1, 0]
+ totals: [1, 1, 1, 1]
```

The original four requests return totals 1, 0, 1, 0. The candidate returns 1 for each. The two positive cases also return a generated `_id`, covered separately by P0-ES-PAGE-03. The VictoriaLogs fixture stores the original array as a JSON string and retains its searchable values. Enforce the thresholds and verify the negative cases with the untouched original inputs.

## P0-ES-TIME-01 · Translate date math in range filters

**Verified on `f6bcdef`.** Both stands return HTTP 200 and zero hits, including the repeat with the original `dt: date` mapping declared and read back on the adapter. Reports are in `var/compatibility/2026-11-24T08-01-04.059Z/` and `var/compatibility/2026-11-24T08-02-32.094Z/`.

The original contradictory ranges on the `dt` date field return HTTP 200 and zero hits. The candidate returns HTTP 502 after VictoriaLogs rejects `dt:<=2002-09-26||/d AND dt:>=2005||/y` as invalid LogsQL. Resolve the Elasticsearch date math for the range comparisons before sending the query to VictoriaLogs.

```sh
docker compose -p kvl-p0-bool-time -f docker/docker-compose.compatibility.yml up -d --build elasticsearch adapter
docker compose -p kvl-p0-bool-time -f docker/docker-compose.compatibility.yml run -T --no-deps --build --rm checks case P0-ES-BOOL
docker compose -p kvl-p0-bool-time -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case P0-ES-TIME
docker compose -p kvl-p0-bool-time -f docker/docker-compose.compatibility.yml down -v
```

## DISC-KQL-COMPOSITION-01 · Execute unqualified KQL terms in Classic Discover

Fixed in the working tree based on `074a1d0`. Fieldless `multi_match` uses `index.query.default_field` for the selected index when configured and searches across log fields otherwise. Both `case DISC-KQL-COMPOSITION` and `case DISC-KQL-BASIC` passed on both stands in `var/compatibility/2026-11-23T15-26-17.454Z/` and `var/compatibility/2026-11-23T15-25-36.179Z/`.

For `(foo or bar) and baz` and `foo or bar and baz or qux`, the reference shows one and three events, respectively. Kibana's candidate batch returns HTTP 400 for the underlying searches with `multi_match requires at least one field`. The field-scoped shorthand `foo:((bar or baz) and not qux)` returns the expected ordered events on both stacks. Honor default-field search semantics for the unqualified expressions.

The replay on `074a1d0` reproduced both errors in `case DISC-KQL-COMPOSITION` and the same error for all eight unqualified expressions in `case DISC-KQL-BASIC`. Reports are in `var/compatibility/2026-11-23T15-07-13.861Z/` and `var/compatibility/2026-11-23T15-07-51.382Z/`.

The new cases above were compared on revision `a065ebe68557a2fc9c5cd8ddd02b7985699971c1` with test changes in the working tree. Replay each case through `case <ID>`. [Commands and setup](TESTING.md#compare-kibana-81925-with-elasticsearch)

## DISC-KQL-BASIC-01 · Preserve the keyword branch of the Classic KQL disjunction

Fixed in the working tree based on `074a1d0`. The adapter translates the multi-word keyword term as one exact value. The original OR returned `total=2` and `[doc-42, doc-1]` on both stands in `var/compatibility/2026-11-23T15-25-36.179Z/`.

On `074a1d0`, `text_field: baz OR keyword_field: foo bar` still loses `doc-1` on the candidate. Kibana emits the same `term` with value `foo bar` for the keyword branch on both stands. The report in `var/compatibility/2026-11-23T15-07-51.382Z/` contains both submitted requests.

```diff
- Elasticsearch: total=2, ids=[doc-42, doc-1]
+ Adapter:       total=1, ids=[doc-42]
```

```sh
docker compose -p kvl-classic-kql -f docker/docker-compose.compatibility.yml run -T --build --rm checks case DISC-KQL-BASIC
docker compose -p kvl-classic-kql -f docker/docker-compose.compatibility.yml down -v
```

## DISC-TIME-INTERSECTION-01 · Include events at the picker upper bound

Fixed in the working tree based on `65a0ad7`. The inclusive picker bound is converted to VictoriaLogs' exclusive end at nanosecond precision. Both stands passed `case DISC-TIME-INTERSECTION` in `var/compatibility/2026-11-23T14-31-01.041Z/`.

Discover sends `gte: 2026-01-03T00:00:10.000Z` and `lte: 2026-01-03T00:00:20.000Z`. The reference returns `last-boundary`, `middle`, `first-boundary`. The candidate returns `middle`, `first-boundary`. The fixture also includes an event one millisecond outside each bound. Preserve the inclusive upper bound without including that extra event.

## DISC-TIME-INTERSECTION-02 · Support time_zone on timestamp ranges emitted by Classic KQL

Fixed in the working tree based on `65a0ad7`. Nested timestamp ranges retain their Boolean scope and honor explicit offsets and IANA time zones. Both stands passed `case DISC-TIME-INTERSECTION` and `case CLASSIC-HISTOGRAM` in `var/compatibility/2026-11-23T14-31-01.041Z/` and `var/compatibility/2026-11-23T14-30-05.247Z/`.

The replay of `case DISC-TIME-RELATIVE` on `074a1d0` also passed on both stands. The 15-minute picker returned two events, and intersecting it with absolute KQL bounds left the same single event. See `var/compatibility/2026-11-23T15-09-54.923Z/`.

The Discover request combines the absolute picker window with KQL date ranges whose DSL includes `time_zone: Africa/Abidjan` (UTC offset zero in this run). The reference returns three, two and zero events for the coincident, overlapping and disjoint filters. The candidate returns `status_exception` with reason `unsupported range operator: time_zone` for all three.

```sh
docker compose -p kvl-compat-time -f docker/docker-compose.compatibility.yml run -T --build --rm checks case DISC-TIME-INTERSECTION
docker compose -p kvl-compat-time -f docker/docker-compose.compatibility.yml down -v
```

The same error is reproduced by `CLASSIC-HISTOGRAM` on revision `016b7f402b489e5093adef03042f989d138866cb`. The report is in `var/compatibility/2026-11-23T13-38-11.231Z/`.

```diff
- Elasticsearch: 14 hits before the click, 12 hits in the selected minute
+ Adapter: HTTP 400 status_exception, unsupported range operator: time_zone, before the click
```

The event-ID control in that case returns the expected bucket counts and rows on both stands and can complete the click and local paging.

```sh
docker compose -p kvl-compat-histogram -f docker/docker-compose.compatibility.yml run -T --build --rm checks case CLASSIC-HISTOGRAM
docker compose -p kvl-compat-histogram -f docker/docker-compose.compatibility.yml down -v
```

## P0-DASH-DISC-01 · Match the exact keyword in a dashboard filter

Fixed in the working tree based on `65a0ad7`. The adapter now compares the whole keyword. Both stands returned only `dashboard-mozilla` in `var/compatibility/2026-11-23T14-31-17.277Z/`.

The saved search panel sends `match_phrase: { agent: "Mozilla" }` against a data view where `agent` is a keyword. The reference returns only `dashboard-mozilla`. The candidate also returns `dashboard-prefix`, whose value is `Mozilla Firefox`. Removing the filter restores the same three rows on both stacks. The saved search opens in Discover on both stacks.

## P0-DASH-DISC-02 · Return the requested highlights to the saved search panel

Fixed for the saved-search keyword phrase in the working tree based on `65a0ad7`. The same `case P0-DASH-DISC` replay reported `highlights=[Mozilla]` on both stands and no highlights after filter removal.

For the same filter, Kibana sends a `highlight` request with its highlight tags on both stacks. The Elasticsearch panel highlights `Mozilla`. The adapter panel shows no highlights, including on the matching `dashboard-mozilla` row. The scenario checks row identity and highlight output independently.

The replay on revision `016b7f402b489e5093adef03042f989d138866cb` records the filtered panel after search and rendering complete. Both stands clear all marks on filter removal and open the same saved search in Discover. The report is in `var/compatibility/2026-11-23T13-37-45.760Z/`.

```diff
- Elasticsearch: ids=[dashboard-mozilla], highlights=[Mozilla]
+ Adapter:       ids=[dashboard-prefix, dashboard-mozilla], highlights=[]
```

Both discrepancies can be replayed with the same scenario.

```sh
docker compose -p kvl-compat-dash -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-DASH-DISC
docker compose -p kvl-compat-dash -f docker/docker-compose.compatibility.yml down -v
```

## DISC-KQL-PRESENCE-01 · Distinguish an empty keyword from missing and null

**Fixed for rows ingested with empty-field metadata.** After the candidate fixture supplies `_kvl_empty_fields`, all five checks pass. The adapter restores `present: ""` in the hit and excludes the metadata field from the response. Existing rows that were ingested without a marker have no distinction to restore. [Ingestion contract](../../API.md#empty-keyword-strings)

Reproduced on `e40cb48` with equivalent keyword mappings. Both stands pass `extension.raw:css` and `absent_field:*`. The reference retains `present: ""`. The raw VictoriaLogs response already omits `present` from the empty, null, and missing rows before the adapter formats the hits. The report includes the raw row observations, outgoing DSL, and a Playwright trace in `var/compatibility/2026-11-24T07-04-47.764Z/`.

```diff
- present:*      → ["nonempty", "empty"]
- NOT present:*  → ["null", "missing"]
- present:""     → ["empty"]
+ present:*      → ["nonempty"]
+ NOT present:*  → ["empty", "null", "missing"]
+ present:""     → ["empty", "null", "missing"]
```

```sh
docker compose -p kvl-classic-dashboard -f docker/docker-compose.compatibility.yml run -T --build --rm checks case DISC-KQL-PRESENCE
docker compose -p kvl-classic-dashboard -f docker/docker-compose.compatibility.yml down -v
```

## A1-AGG-01 · Build date histograms from the requested field and calendar

**Fixed in the working tree based on `3d7c19e`.** The three A1 cases verify the original date keys, DST boundaries, and zero-filled extended bounds. [Verification reports](TEST-SPEC-STATUS.md#повтор-после-исправления-агрегаций)

Reproduced on `3d7c19e`. The fixture verifies the original source values. Three independent differences remain in the date histogram response.

| Case | Elasticsearch | Adapter |
|---|---|---|
| `A1-AGG-FIXED-TZ` | Three 30-second buckets based on `date`. Berlin changes the displayed labels, with `+01:00`. | One bucket at `2026-01-02T00:00:00.000Z` with `doc_count: 3`, based on the ingestion timestamp. Both labels use UTC. |
| `A1-AGG-DST` | New York bucket starts are 23 hours apart. Counts are `[1,5]` without offset and `[2,4]` with `+1h`. | Both requests return one UTC bucket with `doc_count: 6`. |
| `A1-AGG-EXTENDED-BOUNDS` | Date-only labels and counts `[0,1,0,2,0]`. Empty selection yields five zero buckets. | Two nonempty buckets with ISO timestamp labels. Empty selection yields `[]`. |

## A2-AGG-ORDER-01 · Apply terms order and retain omitted document counts

**Fixed in the working tree based on `3d7c19e`.** The six key-order requests and two child-metric requests match the reference.

Reproduced on `3d7c19e`. `A2-AGG-TERMS-ORDER` always returns `val20:3` then `val30:2`, ignoring direction and minimum count. For `_key: desc` and `min_doc_count: 0`, the reference returns `val40:0` then `val30:2` and `sum_other_doc_count: 4`. The candidate omits `sum_other_doc_count`.

In `A2-A3-AGG-TERMS-SUBAGG`, the child maxima are correct. With `size: 1`, the reference selects `cow` with one document and maximum `7`. The candidate selects `sheep` with two documents and maximum `3`. With `size: 3`, both return every group, in a different order.

## DISC-AGG-BREAKDOWN-01 · Return the remaining-bucket count to Discover

**Fixed in the working tree based on `3d7c19e`.** Playwright verifies `Other` and the original filter interaction.

Reproduced on `3d7c19e`. Both sides produce the first three buckets and the legend filter `extension.raw: png` leaves the exact IDs `breakdown-9`, `breakdown-8`.

```diff
- terms result has sum_other_doc_count: 1
- Kibana sends other-filter and shows jpg, css, png, Other
+ terms result has no sum_other_doc_count
+ Kibana sends no other-filter and shows jpg, css, png
```

## A3-AGG-COMPOSITE-AFTER-01 · Expand multivalued keys and resume with the typed cursor

**Fixed in the working tree based on `3d7c19e` for composite terms without child aggregations.** All three cursor checks return the original keys and counts.

Reproduced on `3d7c19e`. The integer `total: 6` matches in all three requests. Elasticsearch expands multivalued sources into scalar keys and excludes rows missing a source. The adapter groups whole JSON arrays as strings and includes missing-source keys. The test verifies that the arrays themselves were loaded intact.

```diff
- fixed after {long:20, kw:"foo"} → long:100, long:1000
- first page cursor: {long:20, kw:"foo"}
- continue with returned cursor → long:100, long:1000
+ fixed after {long:20, kw:"foo"} → []
+ first page contains null keys and cursor {long:"[10,20]", kw:"foo"}
+ continue with returned cursor → long:"[100,0]", long:"[1000,0]"
```

Replay any of these cases on a disposable stand. Run the case commands in sequence and stop the project before running another.

```sh
docker compose -p kvl-agg-replay -f docker/docker-compose.compatibility.yml up -d --build kibana-reference kibana-candidate
docker compose -p kvl-agg-replay -f docker/docker-compose.compatibility.yml build checks
for id in A1-AGG-FIXED-TZ A1-AGG-DST A1-AGG-EXTENDED-BOUNDS A2-AGG-TERMS-ORDER A2-A3-AGG-TERMS-SUBAGG DISC-AGG-BREAKDOWN A3-AGG-COMPOSITE-AFTER; do
  docker compose -p kvl-agg-replay -f docker/docker-compose.compatibility.yml run -T --no-deps --rm checks case "$id"
done
docker compose -p kvl-agg-replay -f docker/docker-compose.compatibility.yml down -v
```

## P0-DASH-FILTER-01 · Keep only the selected pie bucket

**Fixed by `e40cb48`.** The original fixture passes with inferred `bytes: keyword`. The equivalent typed fixture also passes with `bytes: long` on both stands. After clicking, saving, and reopening, only bucket `4886` with two rows remains. Reports are in `var/compatibility/2026-11-23T22-13-07.583Z/` and `var/compatibility/2026-11-24T07-05-33.684Z/`.

The dashboard starts with five buckets. Clicking sector `4886` should create one `bytes` filter and leave only that sector with a count of two. The candidate creates the filter and restores it when the saved dashboard is opened in a new tab. Bucket `48860` still appears with a count of one before saving, after saving, and after reopening. The reference reports `bytes` as `long` and receives the numeric value in `match_phrase`. The candidate reports it as `keyword` and receives a string. The report retains both field capabilities and the actual requests.

```sh
docker compose -p kvl-compat-pie -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-DASH-FILTER
docker compose -p kvl-compat-pie -f docker/docker-compose.compatibility.yml down -v
```

## P1-DASH-PANEL-TIME-01 · Execute the Lens date histogram with a child metric

**Fixed in the working tree based on `3d64176`.** The planner checks time zone
transitions from the beginning of the first requested bucket through the end
of the search window. Both Lens branches passed, with the saved badge, empty
state, restored XY chart, and no search errors. The repeat is in
`var/compatibility/2026-11-24T09-56-05.551Z/`. Child metrics and buckets still
require compatible native date grouping. [Aggregation limits](../../API.md#aggregation-coverage)

On `3d64176` with corrected fixture mappings, both stands report
`bytes: long` and `ip: ip`. The reference renders an empty panel in the
custom window and restores the XY chart when the Dashboard window resumes.
The adapter rejects the Lens async search in both branches. In the by-value
branch, Playwright cannot find the clone action. In the by-reference branch,
the time badge survives reopening and disappears after removal, but the
chart still fails.

The captured Lens request uses `terms(ip)` with a child `date_histogram`
on `@timestamp`, `time_zone: Africa/Abidjan` and a nested `avg(bytes)`.
The observed fixed intervals are `30m` and `12h`. The full request and
response are in `var/compatibility/2026-11-24T09-39-42.999Z/coverage-report.json`.

```diff
- Async search succeeds. Lens shows the empty state or the XY chart for the selected window.
+ The async search reports HTTP 400 unsupported_feature.
+ unsupported aggregation: date_histogram (sub-aggregations require native date bucket grouping)
```

```sh
docker compose -p kvl-lens-time -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P1-DASH-PANEL-TIME
docker compose -p kvl-lens-time -f docker/docker-compose.compatibility.yml down -v
```

## P0-DASH-TIME-01 · Advertise the numeric field required by Dashboard Histogram

**Verified on `e40cb48` with the reference mapping declared on both stands.** Field capabilities report `memory: double`, and Kibana renders ten sectors. The saved-search branch also passes on both fixtures with 12 rows before the time change and a clean empty grid after it. The original fixture exposes inferred `keyword`. The matching mapping is a setup requirement for Histogram. Reports are in `var/compatibility/2026-11-23T22-13-38.588Z/` and `var/compatibility/2026-11-24T07-05-51.947Z/`.

The legacy pie uses a count metric and a Histogram bucket on `memory` with interval `40000`. With the historical window selected, the reference returns ten sectors and advertises `memory` as `double`. The candidate advertises it as `keyword`. Kibana reports that the saved field is invalid for Histogram before issuing the chart search.

The original replay also reproduced the historical `DASH-SAVED-SEARCH-STARTER-01` empty-hit-array defect after switching a separate saved search from twelve documents to the January 2000 window.

```sh
docker compose -p kvl-compat-dash-time -f docker/docker-compose.compatibility.yml run -T --build --rm checks case P0-DASH-TIME
docker compose -p kvl-compat-dash-time -f docker/docker-compose.compatibility.yml down -v
```
