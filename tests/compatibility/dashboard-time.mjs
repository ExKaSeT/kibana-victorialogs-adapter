import assert from 'node:assert/strict';
import { addLibraryPanel, describeSlices, importSavedObject, importSavedSearch, readChart } from './dashboard.mjs';
import { recordSearches } from './discover.mjs';
import { waitUntil } from './fixture.mjs';
import { setAbsoluteTimeRange } from './kibana-time.mjs';

const subject = (page, name) => page.locator(`[data-test-subj~="${name}"]`);
const pie = { id: 'compat-dashboard-time-pie', title: 'Visualization PieChart' };
const search = { id: 'compat-dashboard-time-search', title: 'saved search' };
const beforeData = { from: '2026-01-07T00:00:00.000Z', to: '2026-01-07T00:01:00.000Z' };
const noData = { from: '2000-01-01T00:00:00.000Z', to: '2000-01-01T01:00:00.000Z' };
const expectedSlices = Array.from({ length: 10 }, (_, index) => ({
  key: String(index * 40_000),
  count: index < 2 ? 2 : 1,
}));

function importHistoricalPie(request, kibana, fixture) {
  const indexRefName = 'kibanaSavedObjectMeta.searchSourceJSON.index';
  return importSavedObject(request, kibana, {
    id: pie.id,
    type: 'visualization',
    coreMigrationVersion: '7.17.1',
    migrationVersion: { visualization: '7.17.0' },
    attributes: {
      title: pie.title,
      description: 'PieChart',
      uiStateJSON: '{}',
      version: 1,
      kibanaSavedObjectMeta: { searchSourceJSON: JSON.stringify({
        query: { query_string: { query: '*', analyze_wildcard: true } }, filter: [], indexRefName,
      }) },
      visState: JSON.stringify({
        title: 'New Visualization',
        type: 'pie',
        params: {
          shareYAxis: true, addTooltip: true, addLegend: true, isDonut: false,
          palette: { type: 'palette', name: 'kibana_palette' }, distinctColors: true,
        },
        aggs: [
          { id: '1', type: 'count', schema: 'metric', params: {} },
          { id: '2', type: 'histogram', schema: 'segment',
            params: { field: 'memory', interval: 40_000, extended_bounds: {} } },
        ],
        listeners: {},
      }),
    },
    references: [{ id: fixture.dataViewID, name: indexRefName, type: 'index-pattern' }],
  });
}

function dashboardURL(kibana, { from, to }) {
  const globals = `(time:(from:'${from}',to:'${to}'),refreshInterval:(pause:!t,value:0))`;
  return `${kibana}/app/dashboards#/create?_g=${encodeURIComponent(globals)}`;
}

async function checkStage(evidence, stage, run) {
  const check = { stage };
  evidence.checks.push(check);
  try {
    await run(check);
  } catch (error) {
    check.error = error.message;
  }
}

function waitForDashboardRequest(searches, { time, firstRequest }) {
  return waitUntil('dashboard request includes both selected bounds', 15_000, async () => {
    const hasWindow = searches.slice(firstRequest).some(({ body, completed }) => {
      const query = JSON.stringify(body) ?? '';
      return completed && query.includes(time.from) && query.includes(time.to);
    });
    assert.ok(hasWindow);
  });
}

async function checkPieState(page, check, invalidFieldErrors, populated) {
  check.expected = populated ? { slices: expectedSlices } : { empty: true };
  const outcome = await waitUntil('dashboard pie state', 15_000, async () => {
    const error = invalidFieldErrors.at(-1);
    if (error) return { panelErrors: [error] };
    if (!populated) {
      const empty = await subject(page, 'partitionVisEmptyValues').isVisible();
      assert.equal(empty, true, 'expected the empty pie');
      return { empty };
    }
    const slices = describeSlices(await readChart(page));
    assert.deepEqual(slices, expectedSlices);
    return { slices };
  });
  Object.assign(check, outcome);
  assert.deepEqual(check.panelErrors ?? [], [], 'Kibana must render the memory histogram');
}

async function checkPie(context, kibana, fixture, evidence) {
  const page = await context.newPage();
  await page.addInitScript(() => { window._echDebugStateFlag = true; });
  const searches = recordSearches(page);
  const pageErrors = [];
  const invalidFieldErrors = [];
  page.on('pageerror', ({ message }) => {
    pageErrors.push(message);
    if (message.includes('invalid for use with the "Histogram" aggregation')) invalidFieldErrors.push(message);
  });
  const url = dashboardURL(kibana, beforeData);
  evidence.pages.push({ url, searches, pageErrors });
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    await addLibraryPanel(page, {
      title: pie.title, type: 'visualization', rendered: subject(page, 'dashboardPanel'),
    });
    await checkStage(evidence, 'no sectors before historical window', (check) => {
      return checkPieState(page, check, invalidFieldErrors, false);
    });
    await checkStage(evidence, 'ten sectors in historical window', async (check) => {
      check.time = { from: fixture.start, to: fixture.end };
      check.firstRequest = searches.length;
      await setAbsoluteTimeRange(page, check.time);
      if (invalidFieldErrors.length === 0) await waitForDashboardRequest(searches, check);
      await checkPieState(page, check, invalidFieldErrors, true);
    });
  } finally {
    await page.close();
  }
}

async function checkSavedSearch(context, kibana, fixture, evidence) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const url = dashboardURL(kibana, { from: fixture.start, to: fixture.end });
  evidence.pages.push({ url, searches });
  const grid = subject(page, 'embeddedSavedSearchDocTable');
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    await addLibraryPanel(page, { title: search.title, type: 'search', rendered: grid });
    await checkStage(evidence, 'saved search shows more than ten documents', async (check) => {
      const count = grid.locator('[data-document-number]');
      await waitUntil('saved search document count', 15_000, async () => {
        check.count = Number(await count.getAttribute('data-document-number', { timeout: 1000 }));
        assert.equal(check.count, fixture.events.length);
        assert.ok(check.count > 10);
      });
    });
    await checkStage(evidence, 'saved search shows no results in empty window', async (check) => {
      check.time = noData;
      check.firstRequest = searches.length;
      await setAbsoluteTimeRange(page, check.time);
      await waitForDashboardRequest(searches, check);
      const noResults = grid.locator('.euiDataGrid__noResults');
      const error = page.locator('[data-test-subj="embeddableError"] [data-test-subj="errorMessageMarkdown"]');
      await noResults.or(error).first().waitFor({ state: 'visible' });
      check.panelErrors = await error.allInnerTexts();
      check.noResults = await noResults.isVisible();
      assert.deepEqual(check.panelErrors, [], 'saved search panel must render the empty grid');
      assert.equal(check.noResults, true);
    });
  } finally {
    await page.close();
  }
}

export async function dashboardTime({ context, kibana, fixture, fieldCaps }) {
  const evidence = { fieldCaps, pages: [], checks: [] };
  try {
    await importHistoricalPie(context.request, kibana, fixture);
    await importSavedSearch(context.request, kibana, fixture, {
      ...search, columns: ['bytes', 'agent'],
    });
    await checkStage(evidence, 'pie dashboard setup', () => checkPie(context, kibana, fixture, evidence));
    await checkStage(evidence, 'saved search dashboard setup', () => checkSavedSearch(context, kibana, fixture, evidence));
    const failures = evidence.checks.filter(({ error }) => error);
    assert.equal(failures.length, 0, failures.map(({ stage, error }) => `${stage}: ${error}`).join('\n'));
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  }
}
