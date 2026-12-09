import assert from 'node:assert/strict';
import { mkdir, mkdtemp, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { chromium } from 'playwright';
import { aggregationCases } from './aggregations.mjs';
import { breakdownFixture, classicHistogramFixture, dashboardDiscoverFixture, dashboardPieFixture, dashboardTimeFixture, fixture, gridFixture, prepareMappedUI, prepareUI, relativeTimeFixture, request, timeFixture, waitUntil } from './fixture.mjs';
import { dateNanosSort, dateNanosSource } from './date-nanos.mjs';
import { discoverFilterEditor, filterEditorFixture } from './discover-filter-editor.mjs';
import { discoverMultiField, inferredMultiFieldFixture, multiFieldFixture, prepareMultiField } from './discover-multi-field.mjs';
import { discoverStreamFields, prepareStreamFields, streamFieldsFixture } from './discover-stream-fields.mjs';
import { discoverESQL, discoverESQLHistogram, discoverESQLPagination, esqlDiscoverFixture, esqlHistogramDiscoverFixture, prepareESQLHistogram } from './discover-esql.mjs';
import { esqlFilter, esqlFilterSource } from './esql-rest.mjs';
import { discoverMixedDates, mixedDateFixture, prepareMixedDates } from './discover-mixed-dates.mjs';
import { fieldCaps, fieldCapsSource, multiSearch, multiSearchSource } from './multi-fields.mjs';
import { kqlREST, kqlRESTSource } from './kql-rest.mjs';
import { classicKqlCase } from './kql-classic.mjs';
import { classicKqlMetadata, classicKqlPresence, classicKqlWildcards } from './kql-supplements.mjs';
import { classicKqlNested } from './kql-nested.mjs';
import { searchAfter, searchAfterSource } from './search-after.mjs';
import { dashboardPanelTime, panelTimeFixture } from './dashboard-panel-time.mjs';
import { savedObjectsRestart } from './saved-objects-restart.mjs';
import { paginationREST, paginationSource } from './pagination-rest.mjs';
import { tenantIsolation, tenantIsolationSource } from './tenant-isolation.mjs';
import { boolQuery, boolQuerySource, timeFilters, timeFiltersSource } from './time-bool.mjs';

const elasticsearch = 'http://elasticsearch:9200';
const adapter = 'http://adapter:9200';
const victorialogs = 'http://victorialogs:9428';
const version = '8.19.25';
const readinessTimeout = Number(process.env.COMPAT_READY_TIMEOUT_MS ?? 180_000);
const multiTenantCompose = 'docker compose -p kvl-compat-tenants -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-multi-tenant.yml';
const streamFieldsCompose = 'docker compose -p kvl-stream-fields -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml -f docker/docker-compose.compatibility-stream-fields.yml';
const kibanaSource = '3544eac4694b201b2dfb2ece54b8d28c08389679';
const stands = {
  baseline: { backend: elasticsearch, kibana: 'http://kibana-reference:5601' },
  candidate: { backend: adapter, kibana: 'http://kibana-candidate:5601', victorialogs },
};
const cases = {
  'DISC-KQL-STARTER': {
    requirement: 'Classic Discover displays the exact ordered events matching KQL and an absolute time window.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group1/_discover.ts',
      variant: 'ported',
      note: 'Supplement to the archived FTR scenario using a four-event corpus with distinguishable IDs.',
    },
    load: async () => (await import('./discover.mjs')).discover,
  },
  'DASH-SAVED-SEARCH-STARTER': {
    requirement: 'A dashboard saved-search panel displays the matching events and clears when the time range is empty.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/dashboard/group3/dashboard_time_picker.ts',
      variant: 'ported',
      note: 'Uses a supplemental saved search with exact IDs. The historical pie and archived saved search are separate checks.',
    },
    load: async () => (await import('./dashboard.mjs')).dashboard,
  },
  ...Object.fromEntries(['BEFORE', 'AFTER'].map((phase) => [`SAVED-OBJECTS-${phase}-RESTART`, {
    requirement: `Verify the saved dashboard, search, data view references and exact rows ${phase.toLowerCase()} backend replacement.`,
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/api_integration/apis/saved_objects/export.ts',
      variant: 'adapter-specific',
      note: 'Saved-object export supplies the reference traversal contract. Replacing the backend while preserving the bbolt volume exercises this adapter’s durability requirement in §5.4.',
    },
    isolated: true,
    reproduction: 'node tests/compatibility/restart-stack.mjs',
    ...(phase === 'AFTER' && { prepare: async () => undefined }),
    load: async () => savedObjectsRestart({ create: phase === 'BEFORE' }),
  }])),
  'P0-DASH-DISC': {
    requirement: 'Dashboard saved search highlighting follows filters and its view action opens the saved search in Discover.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/dashboard/group5/saved_search_embeddable.ts',
      variant: 'ported',
      note: 'Playwright starts on the Dashboard listing, creates a dashboard, adds the library search, applies and removes the Mozilla filter, saves in view mode and opens the original search in Discover. Three synthetic events replace the archives and the saved search is imported by API. Exact IDs supplement the highlight assertions after completed panel searches.',
    },
    dataset: dashboardDiscoverFixture,
    load: async () => (await import('./dashboard-discover.mjs')).dashboardDiscover,
  },
  'P0-DASH-FILTER': {
    requirement: 'Clicking a pie sector creates one filter that persists after saving and reopening the dashboard.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/dashboard/group2/dashboard_filter_bar.ts',
      variant: 'ported',
      note: 'Preserves the legacy pie, numeric bytes reference fixture shape, and the 4886 click/save/reopen assertions. Uses six synthetic events and opens the saved dashboard in a new tab at the same time window without URL filters. History and pinned-filter checks remain separate.',
    },
    dataset: { ...dashboardPieFixture, index: dashboardPieFixture.tag, dataViewID: `${dashboardPieFixture.dataViewID}-mapped` },
    prepare: prepareMappedUI,
    load: async () => (await import('./dashboard-filter.mjs')).dashboardFilter,
  },
  'P1-DASH-LENS-BY-VALUE': {
    requirement: 'Edit a cloned by-value Lens panel, preserving its count and rendering the pie chart.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/plugins/shared/dashboard/test/scout/ui/parallel_tests/dashboard_lens_by_value.spec.ts',
      variant: 'ported',
      note: 'Ports the treemap panel-count and pie render cases. The synthetic fixture declares bytes as long on both stands for the source max(bytes) metric.',
    },
    dataset: { ...dashboardPieFixture, index: dashboardPieFixture.tag },
    prepare: prepareMappedUI,
    load: async () => (await import('./dashboard-lens-by-value.mjs')).dashboardLensByValue,
  },
  'P1-DASH-PANEL-TIME': {
    requirement: 'Apply and remove a local Lens time range for by-value and by-reference dashboard panels.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/plugins/shared/dashboard/test/scout/ui/parallel_tests/panel_time_range.spec.ts',
      variant: 'ported',
      note: 'Uses the archive XY dimensions on synthetic January 2026 rows with bytes mapped as long and ip as ip on both stands. Creates the initial dashboard with a library Lens through the dashboard API. Clones it in the UI for the by-value branch and keeps the library reference for the other branch. Checks the saved badge after reopening.',
    },
    dataset: panelTimeFixture,
    prepare: prepareMappedUI,
    isolated: true,
    load: async () => dashboardPanelTime,
  },
  'P1-DASH-SEARCH-BY-VALUE': {
    requirement: 'Clone and unlink a saved-search panel, preserving the correct library links and exact rows.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/plugins/shared/dashboard/test/scout/ui/parallel_tests/dashboard_search_by_value.spec.ts',
      variant: 'ported',
      note: 'Ports both clone and unlink flows. Creates the saved search in Discover on a three-event synthetic fixture. Exact row IDs and reopening the unlinked panel supplement the Scout assertions.',
    },
    dataset: dashboardDiscoverFixture,
    load: async () => (await import('./dashboard-search-by-value.mjs')).dashboardSearchByValue,
  },
  'P0-DASH-TIME': {
    requirement: 'Changing the time picker updates the pie visualization and saved search results on separate dashboards.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/dashboard/group3/dashboard_time_picker.ts',
      variant: 'ported',
      note: 'Ports the first two cases. The memory histogram, ten sectors, modern-grid count above ten, and January 2000 empty range follow upstream. Twelve fixed 2026 events replace the historical archive; the saved search is imported as fixture setup. URL refresh interval and date format remain separate.',
    },
    dataset: { ...dashboardTimeFixture, index: dashboardTimeFixture.tag },
    prepare: prepareMappedUI,
    load: async () => (await import('./dashboard-time.mjs')).dashboardTime,
  },
  'DISC-FILTER-EDITOR-MESSAGES': {
    isolated: true,
    requirement: 'Visual filters apply phrase matches, value alternatives, negation, and field existence to long messages.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group5/_filter_editor.ts',
      variant: 'ported',
      note: 'Uses the upstream Add filter interaction. New long-message fixtures distinguish text phrases, one versus multiple values, and missing fields. The candidate must infer its message type.',
    },
    dataset: filterEditorFixture,
    prepare: prepareUI,
    load: async () => discoverFilterEditor,
  },
  'DISC-STREAM-FIELDS': {
    isolated: true,
    requirement: 'Classic Discover applies keyword stream filters, preserves counts and carries the selector across Load more.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group5/_filter_editor.ts',
      variant: 'adapter-specific',
      note: 'Reuses the filter editor, sidebar and cursor actions to check keyword results and the upstream VictoriaLogs selector.',
    },
    dataset: streamFieldsFixture,
    prepare: prepareStreamFields,
    load: async () => discoverStreamFields,
    reproduction: `${streamFieldsCompose} build checks
${streamFieldsCompose} run -T --build --rm checks case DISC-STREAM-FIELDS`,
  },
  'DISC-SIDEBAR-MULTI-FIELD': {
    isolated: true,
    requirement: 'Discover top values, +/- and exact long-value searches use the declared keyword multi-field.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group6/_sidebar_field_stats.ts',
      variant: 'ported',
      note: 'Reuses the pinned field statistics popover and adds the reported sage_env multi-field, exact filter IDs, and existence and exact-search controls for long ASCII and Unicode values.',
    },
    dataset: multiFieldFixture,
    prepare: prepareMultiField,
    load: async () => discoverMultiField,
  },
  'DISC-SIDEBAR-INFERRED-MULTI-FIELD': {
    isolated: true,
    requirement: 'Discover top values and +/- work on an inferred keyword multi-field with no length limit.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group6/_sidebar_field_stats.ts',
      variant: 'ported',
      note: 'Uses the same sidebar actions as the declared case, with no mapping on the candidate.',
    },
    dataset: inferredMultiFieldFixture,
    prepare: prepareMultiField,
    load: async () => discoverMultiField,
  },
  'DISC-KQL-COMPOSITION': {
    requirement: 'Classic Discover applies KQL grouping, AND precedence and field-scoped Boolean shorthand to log selection.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/packages/shared/kbn-es-query/src/kuery/ast/ast.test.ts',
      variant: 'ported',
      note: 'Run three exact upstream expressions through the Discover UI. The AST tests supply expressions and precedence, and the log fixture supplies distinct events for each branch.',
    },
    load: async () => (await import('./discover.mjs')).discoverComposition,
  },
  'DISC-TIME-INTERSECTION': {
    requirement: 'Discover combines the UTC time picker and timestamp KQL, preserving both inclusive boundaries.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group1/_discover_histogram.ts',
      variant: 'ported',
      note: 'T1 uses the upstream Discover time-change flow and a five-event synthetic corpus with exact boundary IDs. The archived histogram gestures remain open.',
    },
    dataset: timeFixture,
    load: async () => (await import('./discover-time.mjs')).discoverTime,
  },
  'DISC-TIME-RELATIVE': {
    requirement: 'Resolve Last 15 minutes to UTC boundaries and intersect the window with timestamp KQL.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/page_objects/time_picker.ts',
      variant: 'ported',
      note: 'Uses the upstream quick time picker. Synthetic events have minute-scale margins so both browser runs can assert the same results against the live clock.',
    },
    dataset: relativeTimeFixture,
    load: async () => (await import('./discover-time.mjs')).discoverRelativeTime,
  },
  'DISC-SORT-MIXED-DATES': {
    requirement: 'Elasticsearch displays all four mixed-date rows with nine fractional digits. The adapter reports that sorting by the custom timestamp field is unsupported.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group1/_date_nanos_mixed.ts',
      variant: 'ported',
      note: 'The Elasticsearch assertion preserves the upstream UTC range, ordered IDs and displayed fractions. The adapter registers the same field mappings and explicitly rejects the custom sort.',
    },
    dataset: mixedDateFixture,
    prepare: prepareMixedDates,
    load: async () => discoverMixedDates,
  },
  'ES-SORT-DATE-NANOS': {
    requirement: 'Check the reference date_nanos sort values and tie breaking. The adapter rejects sorting log hits by a custom date field.',
    source: dateNanosSource,
    rest: dateNanosSort,
  },
  'P1-ESQL-FILTER': {
    profile: 'esql',
    requirement: 'Combine the top-level bool filter with ES|QL WHERE and return SUM(value)=12 as a long.',
    source: esqlFilterSource,
    rest: esqlFilter,
  },
  'P1-DISC-ESQL': {
    profile: 'esql',
    requirement: 'Render the ES|QL result and histogram, recover from an empty time range, and report parse errors.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/esql/_esql_view.ts',
      variant: 'ported',
      note: 'Ports count-by-geo, empty and restored time ranges, and the four malformed queries. Six synthetic rows, a dedicated index and fixed UTC dates replace the archive.',
    },
    dataset: esqlDiscoverFixture,
    prepare: prepareMappedUI,
    load: async () => discoverESQL,
  },
  'DISC-ESQL-HISTOGRAM-TIME-PARAMS': {
    profile: 'esql',
    requirement: 'Hide the ES|QL histogram without @timestamp and show it for a custom timestamp filtered by named time parameters.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/esql/_esql_view.ts',
      variant: 'ported',
      note: 'Preserves the two query shapes and the April–November 2018 window. Three synthetic flights replace sample data and distinguish events inside and outside the picker window.',
    },
    dataset: esqlHistogramDiscoverFixture,
    prepare: prepareESQLHistogram,
    load: async () => discoverESQLHistogram,
  },
  'DISC-ESQL-PAGINATION': {
    profile: 'esql',
    requirement: 'Keep all six ES|QL rows on one page in Discover and Dashboard despite the Classic setting of five rows.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group2_data_grid3/_data_grid_pagination.ts',
      name: 'should not split ES|QL results into pages', variant: 'ported',
      note: 'Preserves the Classic comparison and saved Dashboard panel flow. A six-row fixture and explicit SORT, LIMIT and KEEP make the complete row list distinguishable.',
    },
    dataset: esqlDiscoverFixture,
    prepare: prepareMappedUI,
    load: async () => discoverESQLPagination,
  },
  'P1-DISC-GRID': {
    requirement: 'Discover pages locally at the configured size and preserves the saved search page size.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group2_data_grid3/_data_grid_pagination.ts',
      variant: 'ported',
      note: 'The 6/10-row settings, reopening and last-page footer use a 12-result sample of 14 synthetic events. Dashboard inheritance and Load more remain separate checks.',
    },
    dataset: gridFixture,
    load: async () => (await import('./discover-grid.mjs')).discoverGrid,
  },
  'DISC-GRID-SIZE-OPTIONS': {
    requirement: 'Collapse pagination at 500 rows and honor per-search and default sizes in dashboard panels.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group2_data_grid3/_data_grid_pagination.ts',
      name: 'should update pagination when rows per page is changed; should render exact number of rows which where configured in the saved search or in settings',
      variant: 'ported',
      note: 'Uses a compact 12-of-14 fixture with two initial pages. Adds exact event IDs. Saves both searches in Discover and opens one dashboard per search.',
    },
    dataset: gridFixture,
    load: async () => (await import('./discover-grid.mjs')).discoverGridSizeOptions,
  },
  'DISC-GRID-LOAD-MORE': {
    requirement: 'Distinguish local paging from Load more and check the cursor and appended event IDs.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group2_data_grid2/_data_grid_footer.ts',
      name: 'should show footer only for the last page and allow to load more',
      variant: 'ported',
      note: 'Uses a compact deterministic fixture. Exact cursor and appended event IDs extend the upstream footer and loading assertions.',
    },
    dataset: gridFixture,
    load: async () => (await import('./discover-grid.mjs')).discoverLoadMore,
  },
  'DISC-GRID-LOAD-MORE-OLD-NEW': {
    requirement: 'Switch Classic Discover to Old-New, page locally, then load the next server page in ascending timestamp order.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group3/_request_counts.ts',
      name: 'should send 2 requests (documents + chart) when sorting',
      variant: 'adapter-specific',
      note: 'Uses the upstream Old-New action and the existing grid fixture. Checks the ordered IDs, cursor and Load more. The traffic override checks bounded document reads.',
    },
    dataset: gridFixture,
    load: async () => (await import('./discover-grid.mjs')).discoverLoadMoreOldNew,
  },
  'DISC-GRID-UNSUPPORTED-SORT': {
    requirement: 'Reject sorting logs by another column in Discover and restore timestamp-sorted results.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group3/_request_counts.ts',
      variant: 'adapter-specific',
      note: 'Elasticsearch accepts the clicked column sort. The adapter displays the unsupported-feature reason and recovers when the timestamp sort is restored.',
    },
    dataset: gridFixture,
    load: async () => (await import('./discover-grid.mjs')).discoverUnsupportedSort,
  },
  'CLASSIC-HISTOGRAM': {
    requirement: 'Classic Discover combines KQL, timestamp sorting and local paging after clicking a populated histogram bucket.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group1/_discover.ts',
      name: 'should modify the time range when a bar is clicked',
      variant: 'ported',
      note: 'Sets the absolute picker window, clicks the center of the chart and checks the picker bounds and first displayed timestamp using a synthetic minute fixture. Total, ordered IDs, request bounds, bucket counts and paging extend the original assertions. A separate event-ID KQL control selects the same events without a timestamp expression.',
    },
    dataset: classicHistogramFixture,
    load: async () => (await import('./classic-histogram.mjs')).classicHistogram,
  },
  ...aggregationCases,
  'DISC-AGG-BREAKDOWN': {
    requirement: 'Verify histogram legend order and exact events after filtering from the legend.',
    source: {
      sha: kibanaSource,
      file: 'src/platform/test/functional/apps/discover/group1/_discover_histogram_breakdown.ts',
      name: 'should choose breakdown field; should add filter using histogram legend values',
      variant: 'ported',
      note: 'Retains extension.raw, the expected legend and filter. Ten synthetic events distinguish the buckets and exact filtered IDs.',
    },
    dataset: breakdownFixture,
    load: async () => (await import('./discover-breakdown.mjs')).discoverBreakdown,
  },
  'ES-KQL-REST': {
    requirement: 'Verify the original Elasticsearch server KQL expectations for the 21 named tests in Classic K1, K2, K4 and K5.',
    source: kqlRESTSource,
    reference: kqlREST,
  },
  'DISC-KQL-BASIC': classicKqlCase('10'),
  'DISC-KQL-MATCH': classicKqlCase('20'),
  'DISC-KQL-RANGE': classicKqlCase('30'),
  'DISC-KQL-EXISTS': classicKqlCase('40'),
  'DISC-KQL-WILDCARDS': classicKqlWildcards,
  'DISC-KQL-PRESENCE': classicKqlPresence,
  'DISC-KQL-METADATA': classicKqlMetadata,
  'DISC-KQL-NESTED': classicKqlNested,
  'ES-PAGINATION-EXTENDED': {
    requirement: 'Check reference offset, collapse and date cursors. The adapter rejects these log pages and preserves invalid offset errors.',
    source: paginationSource,
    rest: paginationREST,
  },
  'P0-ES-PAGE': {
    requirement: 'Check reference totals, page lengths, IDs, indices and sort values. The adapter rejects log pages sorted by age and id.',
    source: searchAfterSource,
    rest: searchAfter,
  },
  'P0-ES-MULTI': {
    requirement: 'Preserve order, hit totals and the missing-index error within an msearch batch.',
    source: multiSearchSource,
    rest: multiSearch,
    isolated: true,
  },
  'P0-ES-FIELDS': {
    requirement: 'Report distinct field types across indices and honor a fields filter in the request body.',
    source: fieldCapsSource,
    rest: fieldCaps,
  },
  'P0-ES-BOOL': {
    requirement: 'Preserve optional should clauses and explicit minimum_should_match with required clauses.',
    source: boolQuerySource,
    rest: boolQuery,
  },
  'P0-ES-TIME': {
    requirement: 'Return zero hits for two contradictory date filters.',
    source: timeFiltersSource,
    rest: timeFilters,
  },
  'TENANT-MSEARCH': {
    profile: 'multi-tenant',
    requirement: 'Route each msearch item by its own index and keep tenant results isolated.',
    source: tenantIsolationSource,
    rest: tenantIsolation,
    reproduction: `${multiTenantCompose} up -d --build elasticsearch adapter\n${multiTenantCompose} run -T --no-deps --build --rm checks case TENANT-MSEARCH`,
  },
};

const [mode = 'starter', id, ...unexpected] = process.argv.slice(2);
if (mode === 'inventory') {
  const { inventory } = await import('./inventory.mjs');
  process.exit(await inventory([id, ...unexpected], cases));
}
const runStarter = mode === 'starter' && id === undefined;
const runPR = mode === 'pr' && id === undefined;
const runBackendCases = mode === 'rest' && id === undefined;
const runMultiTenant = mode === 'multi-tenant' && id === undefined;
const runCase = mode === 'case' && Object.hasOwn(cases, id);
if ((!runStarter && !runPR && !runBackendCases && !runMultiTenant && !runCase) || unexpected.length) {
  console.error(`Usage: inventory <kibana> <elasticsearch> [output] | starter | pr | rest | multi-tenant | case <${Object.keys(cases).join(' | ')}>`);
  process.exit(2);
}
if ((runMultiTenant || (runCase && cases[id].profile === 'multi-tenant')) && process.env.COMPAT_PROFILE !== 'multi-tenant') {
  console.error(`TENANT-MSEARCH requires the multi-tenant Compose override. Run:\n${cases['TENANT-MSEARCH'].reproduction}`);
  process.exit(2);
}
if (!Number.isSafeInteger(readinessTimeout) || readinessTimeout <= 0) {
  console.error('COMPAT_READY_TIMEOUT_MS must be a positive integer');
  process.exit(2);
}

const prCases = ['DISC-KQL-STARTER', 'DISC-GRID-SIZE-OPTIONS', 'A3-AGG-CUMULATIVE-SUM'];
const chosen = runCase
  ? [id]
  : runPR ? prCases : Object.keys(cases).filter((caseID) => {
    const { isolated, profile, rest, reference } = cases[caseID];
    if (runMultiTenant) return profile === 'multi-tenant' && !isolated;
    return !isolated && !profile && (runStarter || rest || reference);
  });
await mkdir('/artifacts', { recursive: true });
let output = join('/artifacts', new Date().toISOString().replaceAll(':', '-'));
try {
  await mkdir(output);
} catch (error) {
  if (error.code !== 'EEXIST') throw error;
  output = await mkdtemp(`${output}-`);
}

function serializeError(error) {
  return {
    message: error.message,
    stack: error.stack,
    expected: error.expected ?? error.cause?.expected,
    actual: error.actual ?? error.cause?.actual,
    details: error.details ?? error.evidence,
  };
}

async function backendReady(backend) {
  return waitUntil(`${backend} readiness`, readinessTimeout, async () => {
    if (backend === adapter) {
      await request(adapter, '/health/ready');
    }
    const root = await request(backend, '/');
    assert.equal(root.version.number, version);
    return root.version.number;
  });
}

async function uiReady(stand) {
  await backendReady(stand.backend);
  await waitUntil(`${stand.kibana} readiness`, readinessTimeout, async () => {
    const status = await request(stand.kibana, '/api/status');
    assert.equal(status.status.overall.level, 'available');
    assert.equal(status.version.number, version);
  });
}

async function runUI(browser, run, caseID, name, stand, ready, dataset) {
  let fieldCaps;
  try {
    fieldCaps = await ready;
  } catch (error) {
    return { status: 'setup-error', error: serializeError(error) };
  }
  const trace = `${caseID}-${name}.zip`;
  const context = await browser.newContext({ timezoneId: 'UTC', locale: 'en-US' });
  try {
    await context.tracing.start({ screenshots: true, snapshots: true });
    const observations = await run({
      context, kibana: stand.kibana, fixture: dataset, fieldCaps,
      stand: name,
      victoriaTraffic: stand.victorialogs && process.env.COMPAT_VL_TRAFFIC_URL,
    });
    await context.tracing.stop();
    return { status: 'passed', observations };
  } catch (error) {
    const result = { status: 'failed', error: serializeError(error) };
    try {
      await context.tracing.stop({ path: join(output, trace) });
      result.trace = trace;
    } catch (traceError) {
      result.traceError = traceError.message;
    }
    return result;
  } finally {
    await context.close();
  }
}

async function runREST(run) {
  for (const [name, stand] of Object.entries(stands)) {
    try {
      await backendReady(stand.backend);
    } catch (error) {
      return { [name]: { status: 'setup-error', error: serializeError(error) } };
    }
  }
  try {
    const { baseline, candidate, requests } = await run({ elasticsearch, adapter, victorialogs });
    return { baseline: { status: 'passed', observations: baseline }, candidate: { status: 'passed', observations: candidate }, requests };
  } catch (error) {
    const { phase, kind, baseline } = error.details ?? {};
    return {
      ...(baseline && { baseline: { status: 'passed', observations: baseline } }),
      [phase ?? 'candidate']: { status: kind === 'setup' ? 'setup-error' : 'failed', error: serializeError(error) },
    };
  }
}

async function runReference(run) {
  const candidate = { status: 'not-applicable' };
  try {
    await backendReady(elasticsearch);
  } catch (error) {
    return { baseline: { status: 'setup-error', error: serializeError(error) }, candidate };
  }
  try {
    return { baseline: { status: 'passed', observations: await run({ elasticsearch }) }, candidate };
  } catch (error) {
    return { baseline: { status: 'failed', error: serializeError(error) }, candidate };
  }
}

const results = [];
const setup = {};
const prepared = new Map();
let browser;
try {
  for (const caseID of chosen) {
    const { requirement, source, load, rest, reference, isolated, profile, dataset = fixture, prepare = prepareMappedUI } = cases[caseID];
    const data = typeof dataset === 'function' ? dataset() : dataset;
    console.log(`Running ${caseID}`);
    let outcome;
    try {
      if (load) {
        const run = await load();
        browser ??= await chromium.launch();
        outcome = Object.fromEntries(await Promise.all(Object.entries(stands).map(async ([name, stand]) => {
          setup[name] ??= uiReady(stand);
          const key = `${name}/${data.dataViewID}`;
          if (!prepared.has(key)) {
            prepared.set(key, setup[name].then(() => prepare(stand.backend, stand.kibana, stand.victorialogs, data)));
          }
          return [name, await runUI(browser, run, caseID, name, stand, prepared.get(key), data)];
        })));
      } else if (reference) {
        outcome = await runReference(reference);
      } else {
        outcome = await runREST(rest);
      }
    } catch (error) {
      outcome = { setupError: serializeError(error) };
    }
    const passed = outcome.baseline?.status === 'passed' && (Boolean(reference) || outcome.candidate?.status === 'passed');
    const status = passed ? 'passed' : outcome.baseline?.status === 'passed' ? 'candidate-failed' : 'unverified';
    const reproduction = cases[caseID].reproduction ?? `docker compose -p ${process.env.COMPOSE_PROJECT || 'kvl-compat'} -f docker/docker-compose.compatibility.yml run -T --build --rm checks case ${caseID}`;
    const upstream = load ? 'kibana' : 'elasticsearch';
    const url = source.url ?? (source.sha ? `https://github.com/elastic/${upstream}/blob/${source.sha}/${source.file}` : undefined);
    results.push({ id: caseID, requirement, source: { ...source, url }, status, reproduction,
      ...(profile && { profile }), ...(isolated && { requiresFreshProject: true }), ...outcome });
    console.log(`${caseID}: ${status} (baseline: ${outcome.baseline?.status ?? 'unrun'}, candidate: ${outcome.candidate?.status ?? 'unrun'})`);
    if (!passed) process.exitCode = 1;
  }
} finally {
  await browser?.close();
  const report = join(output, 'coverage-report.json');
  const metadata = {
    schemaVersion: 1,
    scope: mode,
    kibana: version,
    elasticsearch: version,
    victoriaLogs: '1.54.0',
    adapterRevision: process.env.COMPAT_ADAPTER_REVISION || null,
    adapterStatus: process.env.COMPAT_ADAPTER_STATUS ?? null,
    images: {
      elasticsearch: process.env.COMPAT_ELASTICSEARCH_IMAGE,
      kibana: process.env.COMPAT_KIBANA_IMAGE,
      victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE,
    },
  };
  await writeFile(report, JSON.stringify({ ...metadata, results }, null, 2) + '\n');
  const table = results.map(({ id, baseline, candidate, status }) =>
    `| \`${id}\` | ${baseline?.status ?? 'unrun'} | ${candidate?.status ?? 'unrun'} | ${status} |`);
  const summary = [
    '# Kibana compatibility report',
    '',
    `Adapter revision \`${metadata.adapterRevision ?? 'unrecorded'}\`. Run mode \`${mode}\`.`,
    '',
    '| Case | Elasticsearch | Adapter | Result |',
    '|---|---|---|---|',
    ...table,
    '',
    'See [coverage-report.json](coverage-report.json) for requests, expected and actual values, and browser trace paths.',
    '',
  ];
  await writeFile(join(output, 'coverage-report.md'), summary.join('\n'));
  console.log(report.replace('/artifacts/', 'var/compatibility/'));
}
