import assert from 'node:assert/strict';
import { addLibraryPanel, describeSlices, importSavedObject, readChart, saveDashboard } from './dashboard.mjs';
import { recordSearches } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const title = 'Rendering Test: pie';
const id = 'compat-dashboard-filter-pie';
const bytes = '4886';
const unfiltered = [
  { key: '128', count: 1 }, { key: '1024', count: 1 }, { key: bytes, count: 2 },
  { key: '8192', count: 1 }, { key: '48860', count: 1 },
];
const filtered = [{ key: bytes, count: 2 }];
const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);

async function importPie(request, kibana, fixture) {
  const indexRefName = 'kibanaSavedObjectMeta.searchSourceJSON.index';
  const visualization = {
    id,
    type: 'visualization',
    attributes: {
      title,
      description: '',
      version: 1,
      uiStateJSON: '{}',
      kibanaSavedObjectMeta: { searchSourceJSON: JSON.stringify({
        indexRefName, query: { language: 'lucene', query: '' }, filter: [],
      }) },
      visState: JSON.stringify({
        title,
        type: 'pie',
        params: {
          type: 'pie', addTooltip: true, addLegend: true, legendPosition: 'right', isDonut: true,
          labels: { show: false, values: true, last_level: true, truncate: 100 },
          palette: { type: 'palette', name: 'kibana_palette' }, distinctColors: true,
        },
        aggs: [
          { id: '1', enabled: true, type: 'count', schema: 'metric', params: {} },
          { id: '2', enabled: true, type: 'terms', schema: 'segment', params: {
            field: 'bytes', size: 5, order: 'desc', orderBy: '1',
            otherBucket: false, otherBucketLabel: 'Other', missingBucket: false, missingBucketLabel: 'Missing',
          } },
        ],
      }),
    },
    references: [{ id: fixture.dataViewID, name: indexRefName, type: 'index-pattern' }],
  };
  await importSavedObject(request, kibana, visualization);
}

function checkDashboard(page, evidence, stage, expectedSlices, expectedFilters) {
  const check = { stage, expectedSlices, expectedFilters };
  evidence.checks.push(check);
  return waitUntil(stage, 15_000, async () => {
    const slices = await readChart(page);
    check.slices = describeSlices(slices);
    check.filters = await subject(page, 'filter').allInnerTexts();
    check.filterVerified = false;
    assert.equal(check.filters.length, expectedFilters);
    if (expectedFilters) {
      assert.equal(await subject(page, 'filter-key-bytes').count(), 1);
      assert.match(check.filters[0].replaceAll(',', ''), /\b4886\b/);
    }
    check.filterVerified = true;
    assert.deepEqual(check.slices, expectedSlices);
    return slices;
  });
}

async function checkFilteredDashboard(page, evidence, stage) {
  try {
    await checkDashboard(page, evidence, stage, filtered, 1);
  } catch (error) {
    evidence.checks.at(-1).error = error.message;
  }
}

async function filterBySlice(page, { coords: [x, y] }) {
  await subject(page, 'partitionVisChart').click({ position: { x, y } });
  const menu = subject(page, 'multipleActionsContextMenu');
  await waitUntil('apply the pie slice filter', 10_000, async () => {
    if (await menu.isVisible()) {
      await menu.getByText('Apply filter to current view', { exact: true }).click();
    }
    assert.equal(await subject(page, 'filter-key-bytes').count(), 1);
  });
}

async function openPage(context, url, evidence) {
  const page = await context.newPage();
  await page.addInitScript(() => { window._echDebugStateFlag = true; });
  const searches = recordSearches(page);
  evidence.pages.push({ url, searches });
  await page.goto(url, { waitUntil: 'domcontentloaded' });
  return page;
}

export async function dashboardFilter({ context, kibana, fixture, fieldCaps }) {
  await importPie(context.request, kibana, fixture);
  const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
  const dashboardURL = (route) => `${kibana}/app/dashboards#${route}?_g=${encodeURIComponent(time)}`;
  const evidence = { fieldCaps, checks: [], pages: [] };
  try {
    const page = await openPage(context, dashboardURL('/create'), evidence);
    await addLibraryPanel(page, {
      title, type: 'visualization', rendered: subject(page, 'partitionVisChart'),
    });
    const slices = await checkDashboard(page, evidence, 'unfiltered pie', unfiltered, 0);
    await filterBySlice(page, slices.find(({ name }) => String(name) === bytes));
    await checkFilteredDashboard(page, evidence, 'filter applied from sector');

    await saveDashboard(page, `with filters ${Date.now()}`);
    await page.waitForURL((url) => url.hash.startsWith('#/view/'));
    await checkFilteredDashboard(page, evidence, 'filter remains after saving');

    const savedRoute = new URL(page.url()).hash.slice(1).split('?')[0];
    await page.close();
    const reopened = await openPage(context, dashboardURL(savedRoute), evidence);
    await checkFilteredDashboard(reopened, evidence, 'saved filter restored in new tab');
    const failures = evidence.checks.flatMap(({ error }) => error ? [error] : []);
    assert.equal(failures.length, 0, failures.join('\n'));
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  }
}
