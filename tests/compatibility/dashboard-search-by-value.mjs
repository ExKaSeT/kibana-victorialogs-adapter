import assert from 'node:assert/strict';
import { addLibraryPanel, openPanelMenu, readIDs, saveDashboard } from './dashboard.mjs';
import { saveSearch } from './discover-grid.mjs';
import { discoverURL, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const unlink = 'embeddablePanelAction-unlinkFromLibrary';
const link = 'embeddablePanelAction-saveToLibrary';

async function checkPanelLink(page, title, linked, check) {
  await openPanelMenu(page, title);
  const expectedAction = linked ? unlink : link;
  await subject(page, expectedAction).waitFor({ state: 'visible', timeout: 10_000 });
  check.links.push({ title, linked, action: expectedAction });
  await page.keyboard.press('Escape');
  await subject(page, 'embeddablePanelContextMenuOpen').waitFor({ state: 'hidden', timeout: 5_000 });
}

async function checkPanelRows(page, count, ids) {
  const panels = subject(page, 'embeddablePanel');
  return waitUntil(`${count} Dashboard panels with the expected rows`, 30_000, async () => {
    assert.equal(await panels.count(), count);
    const actual = await Promise.all((await panels.all()).map((panel) => readIDs(panel, 1_000)));
    assert.deepEqual(actual, Array.from({ length: count }, () => ids));
    return actual;
  });
}

export async function dashboardSearchByValue({ context, kibana, fixture }) {
  const setup = await context.newPage();
  const ids = fixture.events.map(({ event_id }) => event_id).reverse();
  const title = `By value saved search ${Date.now()}`;
  const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
  const url = `${kibana}/app/dashboards#/create?_g=${encodeURIComponent(time)}`;
  const evidence = { title, url, checks: [], searches: recordSearches(setup) };
  try {
    await setup.goto(discoverURL(kibana, fixture), { waitUntil: 'domcontentloaded' });
    await waitForResults(setup, { total: ids.length, ids }, 'saved-search fixture', evidence.searches, 0);
    await saveSearch(setup, title);
    for (const operation of ['clone', 'unlink']) {
      const page = await context.newPage();
      const check = { operation, links: [], searches: recordSearches(page) };
      evidence.checks.push(check);
      try {
        await page.setViewportSize({ width: 1400, height: 1400 });
        await page.goto(url, { waitUntil: 'domcontentloaded' });
        await addLibraryPanel(page, {
          title, type: 'search', rendered: subject(page, 'embeddedSavedSearchDocTable'),
        });
        check.initialRows = await checkPanelRows(page, 1, ids);
        await checkPanelLink(page, title, true, check);
        await openPanelMenu(page, title);
        await subject(page, operation === 'clone' ? 'embeddablePanelAction-clonePanel' : unlink).click();
        if (operation === 'clone') {
          check.rows = await checkPanelRows(page, 2, ids);
          await checkPanelLink(page, title, true, check);
          await checkPanelLink(page, `${title} (copy)`, false, check);
        } else {
          await subject(page, 'unlinkPanelSuccess').waitFor({ state: 'visible', timeout: 10_000 });
          await checkPanelLink(page, title, false, check);
          check.rows = await checkPanelRows(page, 1, ids);
          await saveDashboard(page, `Unlinked search dashboard ${Date.now()}`);
          check.savedURL = page.url();
          await page.reload({ waitUntil: 'domcontentloaded' });
          check.reopenedRows = await checkPanelRows(page, 1, ids);
        }
      } catch (error) {
        check.error = error.message;
        check.visiblePanels = await subject(page, 'embeddablePanel').count();
        check.actions = await page.locator('[data-test-subj^="embeddablePanelAction-"]').evaluateAll((nodes) =>
          nodes.map((node) => node.getAttribute('data-test-subj')));
      } finally {
        await page.close();
      }
    }
    assert.deepEqual(evidence.checks.filter(({ error }) => error).map(({ operation, error }) => `${operation}: ${error}`), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await setup.close();
  }
}
