import assert from 'node:assert/strict';
import { createDashboard, openDashboard, readIDs } from './dashboard.mjs';
import { discoverURL, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const ids = { dashboard: 'compat-restart-dashboard', search: 'compat-restart-search' };

async function exportDashboard(request, kibana) {
  const response = await request.post(`${kibana}/api/saved_objects/_export`, {
    headers: { 'kbn-xsrf': 'compatibility' },
    data: { objects: [{ type: 'dashboard', id: ids.dashboard }], includeReferencesDeep: true, excludeExportDetails: true },
  });
  const body = await response.text();
  assert.ok(response.ok(), `export dashboard: HTTP ${response.status()} ${body}`);
  return body.trim().split('\n').map((line) => JSON.parse(line));
}

function checkReferences(objects, fixture) {
  const select = (type, id) => {
    const object = objects.find((item) => item.type === type && item.id === id);
    assert.ok(object, `export must include ${type}/${id}`);
    return object;
  };
  const dashboard = select('dashboard', ids.dashboard);
  const search = select('search', ids.search);
  const dataView = select('index-pattern', fixture.dataViewID);
  assert.equal(dashboard.attributes.title, 'Compatibility dashboard');
  const panels = JSON.parse(dashboard.attributes.panelsJSON);
  assert.equal(panels.length, 1);
  assert.equal(panels[0].type, 'search');
  const { panelIndex, panelRefName, gridData } = panels[0];
  assert.deepEqual(gridData, { i: panelIndex, x: 0, y: 0, w: 36, h: 18 });
  assert.ok(dashboard.references.some(({ type, id, name }) =>
    type === 'search' && id === ids.search && name === `${panelIndex}:${panelRefName}`));
  const source = JSON.parse(search.attributes.kibanaSavedObjectMeta.searchSourceJSON);
  assert.deepEqual(source.query, { language: 'kuery', query: fixture.kql });
  assert.deepEqual(search.attributes.columns, ['event_id', 'error_type']);
  assert.deepEqual(search.attributes.sort, [['@timestamp', 'desc']]);
  assert.ok(search.references.some(({ type, id, name }) =>
    type === 'index-pattern' && id === fixture.dataViewID && name === source.indexRefName));
  assert.equal(dataView.attributes.title, fixture.index);
  assert.equal(dataView.attributes.timeFieldName, '@timestamp');
}

export function savedObjectsRestart({ create }) {
  return async ({ context, kibana, fixture }) => {
    const page = await context.newPage();
    const evidence = { phase: create ? 'before replacement' : 'after replacement', searches: recordSearches(page) };
    try {
      if (create) await createDashboard(context.request, kibana, fixture, ids);
      evidence.objects = await exportDashboard(context.request, kibana);
      checkReferences(evidence.objects, fixture);
      await openDashboard(page, kibana, { from: fixture.start, to: fixture.end }, ids.dashboard);
      evidence.dashboardIDs = await waitUntil('saved dashboard rows', 15_000, async () => {
        const rows = await readIDs(page);
        assert.deepEqual(rows, fixture.expectedIDs);
        return rows;
      });
      const from = new URL(discoverURL(kibana, fixture));
      const time = new URLSearchParams(from.hash.split('?')[1]).get('_g');
      const start = evidence.searches.length;
      await page.goto(`${kibana}/app/discover#/view/${ids.search}?_g=${encodeURIComponent(time)}`);
      evidence.discover = await waitForResults(page, { total: fixture.expectedIDs.length, ids: fixture.expectedIDs },
        'restored saved search', evidence.searches, start, { requireCompletedSearch: true });
      return evidence;
    } catch (error) {
      error.evidence = evidence;
      throw error;
    } finally {
      await page.close();
    }
  };
}
