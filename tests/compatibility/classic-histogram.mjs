import assert from 'node:assert/strict';
import { setDiscoverSettings } from './discover-grid.mjs';
import { discoverURL, readResults, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';
import { setAbsoluteTimeRange } from './kibana-time.mjs';

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const selection = { from: '2026-01-09T00:01:00.000Z', to: '2026-01-09T00:02:00.000Z' };
const queries = [
  { name: 'timestamp KQL', kql: 'level: info and @timestamp >= "2026-01-09T00:00:10.000Z"' },
  { name: 'event ID control', kql: 'level: info and not event_id: excluded-time' },
];
const pageSize = 10;
const showTime = (value) => `Jan 9, 2026 @ ${value.slice(11, 23)}`;

function minuteBuckets(searches) {
  return searches.flatMap(({ aggregations }) => aggregations ?? [])
    .flatMap((aggregations) => Object.values(aggregations))
    .findLast(({ buckets }) => Array.isArray(buckets) && buckets.some(({ key }) => typeof key === 'number'))
    ?.buckets.map(({ key, doc_count }) => ({ time: new Date(key).toISOString(), count: doc_count }));
}

export async function readBuckets(searches, firstRequest, expected) {
  return waitUntil('Discover histogram buckets', 15_000, async () => {
    const buckets = minuteBuckets(searches.slice(firstRequest));
    assert.deepEqual(buckets?.filter(({ count }) => count > 0), expected);
    return buckets;
  });
}

async function checkTimeSelection(page, searches, firstRequest, { from, to }) {
  const showDates = subject(page, 'superDatePickerShowDatesButton');
  if (await showDates.isVisible()) await showDates.click();
  return waitUntil('histogram time selection in picker and search', 15_000, async () => {
    const start = await subject(page, 'superDatePickerstartDatePopoverButton').innerText({ timeout: 1000 });
    const end = await subject(page, 'superDatePickerendDatePopoverButton').innerText({ timeout: 1000 });
    assert.equal(start.trim(), showTime(from));
    assert.equal(end.trim(), showTime(to));
    const hasRange = searches.slice(firstRequest).some(({ body, completed, errors }) => completed && !errors?.length &&
      body?.batch?.some(({ request }) => request?.params?.body?.query?.bool?.filter?.some((filter) => {
        const range = filter.range?.['@timestamp'];
        return range?.gte === from && range.lte === to;
      })));
    assert.ok(hasRange, 'expected a new completed search with the selected UTC range');
    return { start, end };
  });
}

async function checkHistogram(context, kibana, fixture, { name, kql }, selected) {
  const page = await context.newPage();
  const searches = recordSearches(page, { recordAggregations: true });
  const initial = { ...fixture, end: '2026-01-09T00:04:00.000Z' };
  const url = discoverURL(kibana, initial, { interval: 'm', columns: ['@timestamp', 'event_id'] });
  const expectedFiltered = { total: 14, ids: ['late', ...selected].slice(0, pageSize) };
  const evidence = { name, url, kql, searches, expectedFiltered, expectedTime: selection, expectedIDs: selected, stage: 'open' };
  try {
    await page.setViewportSize({ width: 1200, height: 1600 });
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    const chart = subject(page, 'unifiedHistogramChart');
    const chartReady = chart.locator('.echChartStatus[data-ech-render-complete="true"]');
    await chartReady.waitFor({ state: 'attached', timeout: 30_000 });

    evidence.stage = 'set the initial absolute time range';
    const requestedRange = { from: fixture.start, to: fixture.end };
    const firstPicker = searches.length;
    await setAbsoluteTimeRange(page, requestedRange);
    evidence.initialPicker = await checkTimeSelection(page, searches, firstPicker, requestedRange);

    evidence.stage = 'KQL and descending timestamp sort';
    const firstFiltered = searches.length;
    const input = subject(page, 'queryInput');
    await input.fill(kql);
    await input.press('Enter');
    evidence.filtered = await waitForResults(page, expectedFiltered, kql, searches, firstFiltered);
    const middle = { time: selection.from, count: 12 };
    evidence.beforeBuckets = await readBuckets(searches, firstFiltered, [
      { time: fixture.start, count: 1 }, middle, { time: selection.to, count: 1 },
    ]);

    evidence.stage = 'click the middle histogram bucket';
    await chartReady.waitFor({ state: 'attached', timeout: 30_000 });
    const firstSelected = searches.length;
    await chart.locator('.echChart canvas').last().click();
    evidence.firstPage = await waitForResults(page, { total: 12, ids: selected.slice(0, pageSize) },
      'histogram selection', searches, firstSelected);
    evidence.picker = await checkTimeSelection(page, searches, firstSelected, selection);
    evidence.afterBuckets = await readBuckets(searches, firstSelected, [middle]);
    const firstTimestamp = page.locator('[data-test-subj~="docTable"] [data-grid-visible-row-index="0"] ' +
      '[data-gridcell-column-id="@timestamp"] [data-datagrid-cellcontent]');
    evidence.expectedFirstTimestamp = 'Jan 9, 2026 @ 00:01:21.000';
    await waitUntil('first timestamp in the selected histogram bucket', 10_000, async () => {
      evidence.firstTimestamp = (await firstTimestamp.innerText({ timeout: 1000 })).trim();
      assert.equal(evidence.firstTimestamp, evidence.expectedFirstTimestamp);
    });

    evidence.stage = 'second page in the selected bucket';
    const firstPaging = searches.length;
    await subject(page, 'pagination-button-next').press('Enter');
    evidence.secondPage = await waitForResults(page, { total: 12, ids: selected.slice(pageSize) },
      'histogram selection page 2', searches, firstPaging);
    assert.deepEqual(searches.slice(firstPaging), [], 'local paging must not issue another search');
    return { ...evidence, status: 'passed' };
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    return { ...evidence, status: 'failed', error: error.message };
  } finally {
    await page.close();
  }
}

export async function classicHistogram({ context, kibana, fixture }) {
  const restoreSettings = await setDiscoverSettings(context, kibana, {
    'discover:sampleRowsPerPage': pageSize,
    'discover:rowHeightOption': 0,
  });
  try {
    const selected = fixture.events.map(({ event_id }) => event_id).filter((id) => id.startsWith('minute-')).reverse();
    const checks = [];
    for (const query of queries) {
      checks.push(await checkHistogram(context, kibana, fixture, query, selected));
    }
    const failures = checks.filter(({ status }) => status === 'failed');
    if (failures.length) {
      const error = new Error(failures.map(({ name, stage, error }) => `${name} (${stage}): ${error}`).join('\n'));
      error.evidence = { checks };
      throw error;
    }
    return { checks };
  } finally {
    await restoreSettings();
  }
}
