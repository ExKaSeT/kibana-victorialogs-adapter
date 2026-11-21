import assert from 'node:assert/strict';
import { addLibraryPanel, importSavedSearch, readIDs, saveDashboard } from './dashboard.mjs';
import { recordSearches } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const searchId = 'compat-dashboard-discover-search';
const searchTitle = 'Rendering Test: saved search';
const allIDs = ['dashboard-prefix', 'dashboard-mozilla', 'dashboard-chrome'];
const subject = (page, name) => page.locator(`[data-test-subj~="${name}"]`);
const panelAction = 'embeddablePanelAction-ACTION_VIEW_SAVED_SEARCH';
const renderedGrid = '[data-test-subj="embeddedSavedSearchDocTable"] ' +
  '[data-test-subj="discoverDocTable"][data-render-complete="true"]';

async function checkRows(page, expected) {
  return waitUntil('dashboard saved search rows', 12_000, async () => {
    const actual = await readIDs(page);
    assert.deepEqual(actual, expected);
    return actual;
  });
}

async function chooseFilterOption(page, editor, listName, value) {
  const list = subject(editor, listName);
  await subject(list, 'comboBoxSearchInput').fill(value);
  await page.locator(`.euiFilterSelectItem[title="${value}"]`).click();
}

async function applyAgentFilter(page) {
  await subject(page, 'addFilter').click();
  const editor = subject(page, 'addFilterPopover');
  await chooseFilterOption(page, editor, 'filterFieldSuggestionList', 'agent');
  await chooseFilterOption(page, editor, 'filterOperatorList', 'is');
  await subject(editor, 'filterParams').locator('input').fill('Mozilla');
  await subject(editor, 'saveFilter').click();
  await editor.waitFor({ state: 'hidden' });
}

async function checkPanelUpdate(page, searches, check, { ids, hasHighlights }) {
  check.expected = { ids, hasHighlights };
  await waitUntil(check.name, 12_000, async () => {
    assert.ok(searches.slice(check.firstRequest).some(({ completed }) => completed),
      'expected a completed panel search after changing filters');
    assert.ok(await page.locator(renderedGrid).isVisible(), 'expected the panel to finish rendering');
    check.ids = await readIDs(page);
    check.highlights = await page.locator(renderedGrid).locator('mark').allInnerTexts();
    assert.deepEqual({ ids: check.ids, hasHighlights: check.highlights.length > 0 }, check.expected);
  });
}

async function saveAndOpenDiscover(page, dashboardTitle, check) {
  await saveDashboard(page, dashboardTitle);
  const exitEditMode = subject(page, 'dashboardViewOnlyMode');
  const enterEditMode = subject(page, 'dashboardEditMode');
  await exitEditMode.or(enterEditMode).filter({ visible: true }).first().waitFor();
  if (await exitEditMode.isVisible()) await exitEditMode.click();
  await enterEditMode.waitFor({ state: 'visible' });
  check.viewMode = true;
  await page.locator(renderedGrid).waitFor({ state: 'visible' });
  const panel = subject(page, 'dashboardPanel');
  await panel.hover();
  const action = subject(page, panelAction);
  if (!(await action.isVisible())) await subject(panel, 'embeddablePanelToggleMenuIcon').click();
  await action.click();
  await page.waitForURL((url) =>
    url.pathname === '/app/discover' && url.hash.split('?')[0] === `#/view/${searchId}`);
  const breadcrumb = page.locator('[data-test-subj="breadcrumb last"]');
  await breadcrumb.waitFor({ state: 'visible' });
  return { url: page.url(), title: await breadcrumb.innerText() };
}

async function runStep(evidence, name, run) {
  const check = { name, firstRequest: evidence.searches.length };
  evidence.checks.push(check);
  try {
    await run(check);
  } catch (error) {
    check.error = error.message;
  }
}

export async function dashboardDiscover({ context, kibana, fixture }) {
  await importSavedSearch(context.request, kibana, fixture, {
    id: searchId, title: searchTitle, columns: ['event_id', 'agent'],
  });
  const page = await context.newPage();
  const time = `(from:'${fixture.start}',to:'${fixture.end}')`;
  const url = `${kibana}/app/dashboards#/list?_g=${encodeURIComponent(`(time:${time})`)}`;
  const evidence = { url, searches: recordSearches(page), checks: [], searchId, searchTitle };
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    await subject(page, 'newItemButton').click();
    await page.waitForURL((destination) => destination.hash.split('?')[0] === '#/create');
    await addLibraryPanel(page, {
      title: searchTitle, type: 'search', rendered: subject(page, 'embeddedSavedSearchDocTable'),
    });
    evidence.initialIDs = await checkRows(page, allIDs);
    await runStep(evidence, 'filter highlights matching text', async (check) => {
      await applyAgentFilter(page);
      await checkPanelUpdate(page, evidence.searches, check, {
        ids: ['dashboard-mozilla'], hasHighlights: true,
      });
    });
    await runStep(evidence, 'removing the filter clears highlights', async (check) => {
      await subject(page, 'showQueryBarMenu').click();
      await subject(page, 'filter-sets-removeAllFilters').click();
      await checkPanelUpdate(page, evidence.searches, check, { ids: allIDs, hasHighlights: false });
    });
    await runStep(evidence, 'open the saved search in Discover', async (check) => {
      check.destination = await saveAndOpenDiscover(page, `Dashboard With Saved Search ${Date.now()}`, check);
      assert.equal(check.destination.title.trim(), searchTitle);
    });
    const failures = evidence.checks.filter(({ error }) => error);
    assert.equal(failures.length, 0, failures.map(({ name, error }) => `${name}: ${error}`).join('\n'));
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
