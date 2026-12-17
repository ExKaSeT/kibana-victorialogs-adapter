import assert from 'node:assert/strict';
import { describeBatchedSearch } from './kibana-search.mjs';

const dashboardId = 'compat-dashboard';
const searchId = 'compat-saved-search';
const panelId = 'compat-search-panel';
const searchTitle = 'Compatibility saved search';
const emptyWindow = { from: '2000-01-01T00:00:00.000Z', to: '2000-01-01T01:00:00.000Z' };
const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);

export async function openPanelMenu(page, title) {
  const panel = subject(page, 'dashboardPanel').filter({ has: page.getByText(title, { exact: true }) });
  await panel.hover({ timeout: 10_000 });
  await subject(panel, 'embeddablePanelToggleMenuIcon').click({ timeout: 10_000 });
}

export async function addLibraryPanel(page, { title, type, rendered }) {
  await subject(page, 'dashboardAddFromLibraryButton').click();
  const library = subject(page, 'dashboardAddPanel');
  await subject(library, 'savedObjectFinderSearchInput').fill(`type:(${type}) "${title}"`);
  await subject(library, `savedObjectTitle${title.replaceAll(' ', '-')}`).press('Enter');
  await rendered.waitFor({ state: 'attached' });
  await subject(library, 'euiFlyoutCloseButton').click();
  await library.waitFor({ state: 'hidden' });
}

export async function saveDashboard(page, title) {
  await subject(page, 'dashboardInteractiveSaveMenuItem').click();
  await subject(page, 'savedObjectTitle').fill(title);
  await subject(page, 'confirmSaveSavedObjectButton').click();
  await subject(page, 'saveDashboardSuccess').waitFor({ state: 'visible' });
  await subject(page, 'savedObjectTitle').waitFor({ state: 'hidden' });
}

export async function readChart(page) {
  const status = subject(page, 'partitionVisChart').locator('.echChartStatus');
  const state = await status.first().evaluateAll((elements) =>
    elements[0]?.getAttribute('data-ech-debug-state'));
  return JSON.parse(state ?? '{}').partition?.[0]?.partitions ?? [];
}

export function describeSlices(slices) {
  return slices.map(({ name, value }) => ({ key: String(name), count: value }))
    .sort((left, right) => Number(left.key) - Number(right.key));
}

async function responseJSON(response, operation) {
  const body = await response.text();
  assert.ok(response.ok(), `${operation} returned HTTP ${response.status()}: ${body}`);
  return JSON.parse(body);
}

export async function importSavedSearch(request, kibana, fixture, { id, title, columns }) {
  const dataViewRef = 'kibanaSavedObjectMeta.searchSourceJSON.index';
  const search = {
    id,
    type: 'search',
    attributes: {
      title,
      description: '',
      columns,
      sort: [['@timestamp', 'desc']],
      kibanaSavedObjectMeta: {
        searchSourceJSON: JSON.stringify({
          indexRefName: dataViewRef,
          query: { language: 'kuery', query: fixture.kql },
          filter: [],
        }),
      },
    },
    references: [{ id: fixture.dataViewID, name: dataViewRef, type: 'index-pattern' }],
  };
  const result = await importSavedObject(request, kibana, search);
  const [imported] = result.successResults ?? [];
  assert.equal(imported?.destinationId ?? imported?.id, id,
    `saved search import resolved an unexpected ID: ${JSON.stringify(imported)}`);
}

export async function importSavedObject(request, kibana, object) {
  const importResult = await responseJSON(await request.post(`${kibana}/api/saved_objects/_import?overwrite=true`, {
    headers: { 'kbn-xsrf': 'compatibility' },
    multipart: {
      file: {
        name: `${object.type}.ndjson`,
        mimeType: 'application/ndjson',
        buffer: Buffer.from(`${JSON.stringify(object)}\n`),
      },
    },
  }), `import ${object.type}`);
  assert.equal(importResult.success, true, `import ${object.type}: ${JSON.stringify(importResult)}`);
  return importResult;
}

export async function createDashboard(request, kibana, fixture, ids = {}) {
  const { dashboard: targetDashboard = dashboardId, search: targetSearch = searchId } = ids;
  await importSavedSearch(request, kibana, fixture, {
    id: targetSearch, title: searchTitle, columns: ['event_id', 'error_type'],
  });
  const panelRefName = `panel_${panelId}`;
  const dashboardURL = `${kibana}/api/dashboards/dashboard/${targetDashboard}`;
  const dashboardRequest = {
    headers: { 'kbn-xsrf': 'compatibility', 'elastic-api-version': '1', 'x-elastic-internal-origin': 'kibana' },
    data: {
      attributes: {
        title: 'Compatibility dashboard',
        panels: [{
          type: 'search',
          panelIndex: panelId,
          panelRefName,
          gridData: { i: panelId, x: 0, y: 0, w: 36, h: 18 },
          panelConfig: {},
        }],
      },
      references: [{ id: targetSearch, type: 'search', name: `${panelId}:${panelRefName}` }],
    },
  };
  const created = await request.post(dashboardURL, dashboardRequest);
  const saved = await responseJSON(created.status() === 409
    ? await request.put(dashboardURL, dashboardRequest)
    : created, 'save dashboard');
  assert.equal(saved.item.id, targetDashboard);
  assert.deepEqual(saved.item.attributes.panels.map(({ type }) => type), ['search']);
}

export async function openDashboard(page, kibana, { from, to }, id = dashboardId) {
  const state = `(time:(from:'${from}',to:'${to}'),refreshInterval:(pause:!t,value:0))`;
  await page.goto(`${kibana}/app/dashboards#/view/${id}?_g=${encodeURIComponent(state)}`);
  await page.getByText(searchTitle, { exact: true }).first().waitFor({ state: 'visible' });
}

export async function readIDs(page, timeout) {
  const cells = page.locator('[data-test-subj="dataGridRowCell"][data-gridcell-column-id="event_id"]');
  const values = cells.locator('.unifiedDataTable__cellValue');
  await values.first().waitFor({ state: 'visible', timeout });
  return values.evaluateAll(items => items
    .map(value => ({
      index: Number(value.closest('[data-gridcell-visible-row-index]').dataset.gridcellVisibleRowIndex),
      text: value.innerText.trim(),
    }))
    .sort((left, right) => left.index - right.index)
    .map(cell => cell.text));
}

async function checkEmptyWindow(page, kibana) {
  let searchResponse;
  const recordSearchResponse = (response) => {
    const request = response.request();
    if (new URL(request.url()).pathname !== '/internal/bsearch') return;
    const body = request.postData() ?? '';
    if (body.includes(emptyWindow.from) && body.includes(emptyWindow.to)) searchResponse = response;
  };
  page.on('response', recordSearchResponse);
  // The upstream FTR data-grid service uses this selector for the empty state.
  const noResults = page.locator('.euiDataGrid__noResults');
  const panelError = page.locator('[data-test-subj="embeddableError"] [data-test-subj="errorMessageMarkdown"]');
  const cells = page.locator('[data-test-subj="dataGridRowCell"][data-gridcell-column-id="event_id"]');
  try {
    await openDashboard(page, kibana, emptyWindow);
    await noResults.or(panelError).waitFor({ state: 'visible' });
    const messages = await panelError.allInnerTexts();
    assert.deepEqual(messages, [], 'saved search panel errors instead of showing an empty grid');
    const emptyRows = await cells.count();
    assert.equal(emptyRows, 0, 'saved search rows in an empty dashboard time window');
    return emptyRows;
  } catch (error) {
    error.evidence = {
      time: emptyWindow,
      expected: { panel: 'empty grid', rowIDs: [], total: 0, hits: [] },
      actual: {
        panelErrors: await panelError.allInnerTexts(),
        rowIDs: await cells.locator('.unifiedDataTable__cellValue').allInnerTexts(),
      },
      search: await describeBatchedSearch(searchResponse),
    };
    throw error;
  } finally {
    page.off('response', recordSearchResponse);
  }
}

export async function dashboard({ context, kibana, fixture }) {
  await createDashboard(context.request, kibana, fixture);
  const page = await context.newPage();
  const window = { from: fixture.start, to: fixture.end };
  await openDashboard(page, kibana, window);
  const inRange = await readIDs(page);
  assert.deepEqual(inRange, fixture.expectedIDs, 'saved search rows within dashboard time window');

  const emptyRows = await checkEmptyWindow(page, kibana);

  const reopenedPage = await context.newPage();
  await openDashboard(reopenedPage, kibana, window);
  const reopened = await readIDs(reopenedPage);
  assert.deepEqual(reopened, fixture.expectedIDs, 'saved search rows after reopening dashboard');
  return { inRange, emptyRows, reopened };
}
