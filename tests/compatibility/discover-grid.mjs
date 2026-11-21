import assert from 'node:assert/strict';
import { addLibraryPanel, readIDs } from './dashboard.mjs';
import { discoverURL, readResults, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';
import { describeBatchedSearch } from './kibana-search.mjs';

const subject = (page, name) => page.locator(`[data-test-subj~="${name}"]`);
const footer = 'unifiedDataTableFooter';
const sampleSize = 12;
const rowsPerPage = 6;

async function checkPage(page, ids, isLastPage, searches) {
  await waitForResults(page, { total: 14, ids }, 'Discover page', searches, searches.length);
  await waitUntil('sample-size footer visibility', 10_000, async () => {
    assert.equal(await subject(page, footer).isVisible(), isLastPage);
  });
}

async function goToNextPage(page, ids, evidence) {
  const firstRequest = evidence.searches.length;
  await subject(page, 'pagination-button-next').press('Enter');
  await checkPage(page, ids, true, evidence.searches);
  const requests = evidence.searches.slice(firstRequest);
  evidence.transitions.push({ ids, newSearchRequests: requests });
  assert.deepEqual(requests, [], 'paging through the loaded sample must not issue another search');
}

export async function saveSearch(page, title) {
  await subject(page, 'discoverSaveButton').click();
  await subject(page, 'savedObjectTitle').fill(title);
  await subject(page, 'confirmSaveSavedObjectButton').click();
  await page.waitForURL(/#\/view\//);
}

export async function setDiscoverSettings(context, kibana, changes) {
  const settingsURL = `${kibana}/api/kibana/settings`;
  const before = await context.request.get(settingsURL);
  assert.ok(before.ok(), `read settings: HTTP ${before.status()}`);
  const { settings } = await before.json();
  const restore = Object.fromEntries(Object.keys(changes).map((key) => [key, settings[key]?.userValue ?? null]));
  const saveSettings = async (values) => {
    const response = await context.request.post(settingsURL, {
      headers: { 'kbn-xsrf': 'compatibility-test' },
      data: { changes: values },
    });
    assert.ok(response.ok(), `write settings: HTTP ${response.status()} ${await response.text()}`);
  };
  await saveSettings(changes);
  return () => saveSettings(restore);
}

function gridSettings(fixture) {
  return {
    defaultIndex: fixture.dataViewID,
    'timepicker:timeDefaults': JSON.stringify({ from: fixture.start, to: fixture.end }),
    'discover:sampleSize': sampleSize,
    'discover:sampleRowsPerPage': rowsPerPage,
    'discover:rowHeightOption': 0,
    hideAnnouncements: true,
  };
}

export async function discoverGrid({ context, kibana, fixture }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const title = `Compatibility grid pagination ${Date.now()}`;
  const ordered = fixture.events.map(({ event_id }) => event_id).reverse().slice(0, sampleSize);
  const evidence = { url: discoverURL(kibana, fixture), title, searches, ordered, transitions: [], stage: 'setup' };
  let restoreSettings;
  try {
    restoreSettings = await setDiscoverSettings(context, kibana, gridSettings(fixture));
    await page.setViewportSize({ width: 1200, height: 2000 });
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    evidence.stage = 'default six rows';
    await checkPage(page, ordered.slice(0, 6), false, searches);
    await goToNextPage(page, ordered.slice(6), evidence);

    evidence.stage = 'save ten rows';
    await page.reload({ waitUntil: 'domcontentloaded' });
    await checkPage(page, ordered.slice(0, 6), false, searches);
    await subject(page, 'tablePaginationPopoverButton').click();
    await subject(page, 'tablePagination-10-rows').click();
    await checkPage(page, ordered.slice(0, 10), false, searches);
    await saveSearch(page, title);
    evidence.savedURL = page.url();

    evidence.stage = 'new search returns to six rows';
    await subject(page, 'discoverNewButton').click();
    const pageSize = subject(page, 'tablePaginationPopoverButton');
    await waitUntil('new search page size', 15_000, async () => {
      assert.match(await pageSize.innerText({ timeout: 1000 }), /Rows per page:\s*6/);
      const count = await page.locator('[data-test-subj~="docTable"] [data-grid-visible-row-index]').count();
      assert.equal(count, 6);
    });

    evidence.stage = 'reopen saved search at ten rows';
    await subject(page, 'discoverOpenButton').click();
    await subject(page, `savedObjectTitle${title.replaceAll(' ', '-')}`).click();
    await page.waitForURL(/#\/view\//);
    await checkPage(page, ordered.slice(0, 10), false, searches);
    await goToNextPage(page, ordered.slice(10), evidence);
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
    await restoreSettings?.();
  }
}

async function choosePageSize(page, size) {
  await subject(page, 'tablePaginationPopoverButton').click();
  await subject(page, `tablePagination-${size}-rows`).click();
}

async function checkDashboardSize(context, kibana, fixture, title, expected, evidence) {
  const page = await context.newPage();
  const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
  const check = { title, expected, searches: recordSearches(page) };
  evidence.dashboards.push(check);
  try {
    await page.setViewportSize({ width: 1200, height: 1600 });
    await page.goto(`${kibana}/app/dashboards#/create?_g=${encodeURIComponent(time)}`);
    const panel = subject(page, 'embeddedSavedSearchDocTable');
    await addLibraryPanel(page, { title, type: 'search', rendered: panel });
    await waitUntil('Dashboard saved search page size and rows', 15_000, async () => {
      check.rows = await readIDs(page);
      check.pageSize = await subject(panel, 'tablePaginationPopoverButton').innerText({ timeout: 1000 });
      assert.match(check.pageSize, new RegExp(`Rows per page:\\s*${expected.length}\\b`));
      assert.deepEqual(check.rows, expected);
    });
  } finally {
    await page.close();
  }
}

export async function discoverGridSizeOptions({ context, kibana, fixture }) {
  let page = await context.newPage();
  const defaultSearches = recordSearches(page);
  const ordered = fixture.events.map(({ event_id }) => event_id).reverse().slice(0, sampleSize);
  const evidence = { url: discoverURL(kibana, fixture), defaultSearches, dashboards: [], stage: 'setup' };
  const suffix = Date.now();
  const savedTitle = `Grid saved size ${suffix}`;
  const defaultTitle = `Grid default size ${suffix}`;
  let restoreSettings;
  try {
    restoreSettings = await setDiscoverSettings(context, kibana, gridSettings(fixture));
    await page.setViewportSize({ width: 1200, height: 2000 });
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    evidence.stage = 'save search with default rows';
    await checkPage(page, ordered.slice(0, rowsPerPage), false, defaultSearches);
    await saveSearch(page, defaultTitle);
    const defaultID = new URL(page.url()).hash.split('?')[0].split('/').at(-1);
    const savedDefault = await context.request.get(`${kibana}/api/saved_objects/search/${defaultID}`);
    assert.ok(savedDefault.ok(), `read default saved search: HTTP ${savedDefault.status()}`);
    const { attributes } = await savedDefault.json();
    assert.equal(attributes.rowsPerPage, undefined, 'default search must not set rowsPerPage');

    // A hash-only navigation in the same tab can retain the saved search ID.
    await page.close();
    page = await context.newPage();
    const searches = recordSearches(page);
    evidence.searches = searches;
    await page.setViewportSize({ width: 1200, height: 2000 });
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    evidence.stage = '500 rows';
    await checkPage(page, ordered.slice(0, rowsPerPage), false, searches);
    for (const number of [0, 1]) await subject(page, `pagination-button-${number}`).waitFor({ state: 'visible' });
    await choosePageSize(page, 500);
    await checkPage(page, ordered, true, searches);
    await subject(page, 'pagination-button-1').waitFor({ state: 'hidden' });
    evidence.singlePage = await readResults(page);
    evidence.footer = await subject(page, footer).innerText();
    assert.match(evidence.footer, /Search results are limited to 12 documents/);

    evidence.stage = 'save ten rows';
    await choosePageSize(page, 10);
    await checkPage(page, ordered.slice(0, 10), false, searches);
    await saveSearch(page, savedTitle);
    evidence.savedURL = page.url();
    const savedID = new URL(evidence.savedURL).hash.split('?')[0].split('/').at(-1);
    assert.notEqual(savedID, defaultID, 'the saved page size needs a separate saved search');

    evidence.stage = 'dashboard saved size';
    await checkDashboardSize(context, kibana, fixture, savedTitle, ordered.slice(0, 10), evidence);
    evidence.stage = 'dashboard default size';
    await checkDashboardSize(context, kibana, fixture, defaultTitle, ordered.slice(0, rowsPerPage), evidence);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
    await restoreSettings?.();
  }
}

function documentRequests({ body }) {
  return (body?.batch ?? [])
    .filter(({ options }) => options?.executionContext?.description === 'fetch more documents')
    .map(({ request }) => request.params.body);
}

function recordSampleHits(page) {
  const samples = [];
  page.on('response', async (response) => {
    if (new URL(response.url()).pathname !== '/internal/bsearch') return;
    try {
      const batch = await describeBatchedSearch(response);
      const requests = batch.request?.batch;
      if (requests?.length !== 1 || requests[0].options?.executionContext?.description !== 'fetch documents') return;
      for (const result of batch.responses ?? []) {
        const hits = result.hits?.hits;
        if (Array.isArray(hits) && hits.length === sampleSize) {
          samples.push(hits.map((hit) => ({
            id: hit.fields?.event_id?.[0] ?? hit._source?.event_id ?? null,
            sort: hit.sort ?? null,
          })));
        }
      }
    } catch {
      // waitUntil reports a missing sample with the request evidence.
    }
  });
  return samples;
}

export async function discoverLoadMore({ context, kibana, fixture }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const samples = recordSampleHits(page);
  const ordered = fixture.events.map(({ event_id }) => event_id).reverse();
  const expectedMore = ordered.slice(sampleSize);
  const evidence = {
    url: discoverURL(kibana, fixture), searches, transitions: [], stage: 'initial sample',
    expectedSample: ordered.slice(0, sampleSize), expectedMore,
  };
  let restoreSettings;
  try {
    restoreSettings = await setDiscoverSettings(context, kibana, gridSettings(fixture));
    await page.setViewportSize({ width: 1200, height: 2000 });
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await checkPage(page, ordered.slice(0, rowsPerPage), false, searches);
    await waitUntil('initial document batch', 10_000, () => assert.ok(samples.length));
    evidence.initialSample = samples.at(-1);
    assert.deepEqual(evidence.initialSample.map(({ id }) => id), evidence.expectedSample);

    evidence.stage = 'local pagination';
    await goToNextPage(page, ordered.slice(rowsPerPage, sampleSize), evidence);
    assert.equal(await subject(page, 'pagination-button-2').isVisible(), false);
    evidence.footerText = await subject(page, footer).innerText();
    assert.match(evidence.footerText, /Search results are limited to 12 documents\./);

    evidence.stage = 'load more';
    const cursor = evidence.initialSample.at(-1).sort;
    evidence.expectedCursor = cursor;
    const loadMore = subject(page, 'dscGridSampleSizeFetchMoreLink');
    evidence.loadMoreVisible = await loadMore.isVisible();
    assert.ok(evidence.loadMoreVisible, cursor
      ? 'the grid must expose Load more when two matching hits are still missing'
      : 'Load more is absent and the last sampled hit has no sort cursor');
    assert.ok(await loadMore.isEnabled(), 'Load more must be enabled with automatic refresh paused');
    const notifications = subject(page, 'globalToastList');
    evidence.notifications = await notifications.allInnerTexts();
    const closeButtons = await notifications.locator('[data-test-subj~="toastCloseButton"]').all();
    for (const close of closeButtons.reverse()) {
      if (await close.isVisible()) await close.click({ timeout: 5000 });
    }
    const firstRequest = searches.length;
    await loadMore.click();
    await waitUntil('Load more document request', 15_000, () => {
      evidence.loadMoreRequests = searches.slice(firstRequest).flatMap(documentRequests);
      assert.ok(evidence.loadMoreRequests.length, 'expected a fresh document search after Load more');
    });
    assert.ok(Array.isArray(cursor) && cursor.length > 0, 'the last sampled hit must supply a sort cursor');
    assert.deepEqual(evidence.loadMoreRequests[0].search_after, cursor, 'Load more must reuse the last sampled hit sort values');

    evidence.stage = 'appended rows';
    await checkPage(page, ordered.slice(rowsPerPage, sampleSize), false, searches);
    await subject(page, 'pagination-button-2').press('Enter');
    await checkPage(page, expectedMore, false, searches);
    evidence.actualMore = await readResults(page);
    assert.equal(await subject(page, 'pagination-button-3').isVisible(), false);
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
    await restoreSettings?.();
  }
}
