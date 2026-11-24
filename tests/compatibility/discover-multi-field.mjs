import assert from 'node:assert/strict';
import { discoverURL, documentQueries, readResults, recordSearches, waitForResults } from './discover.mjs';
import { defineLogMappings, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';

const field = 'container.labels.sage_env';
const keyword = field + '.keyword';
const tag = 'compat-discover-sage-env';
const environment = 'perf-2-env';
const regression = 'perf-regress-2-env';
const start = '2026-02-23T00:00:00.000Z';
const end = '2026-02-23T00:01:00.000Z';
const extendedEnd = '2026-02-23T00:02:00.000Z';
const ids = ['sage-2', 'sage-regress', 'sage-1'];

export const multiFieldFixture = {
  index: tag,
  tag,
  dataViewID: tag,
  start,
  end,
  baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
  extraFieldTypes: {
    container: { properties: { labels: { properties: {
      sage_env: { type: 'text', fields: { keyword: { type: 'keyword', ignore_above: 256 } } },
    } } } },
  },
  events: [
    ['sage-1', '00:00:01', environment],
    ['sage-regress', '00:00:02', regression],
    ['sage-2', '00:00:03', environment],
    ['sage-long', '00:01:01', 'x'.repeat(257)],
    ['sage-limit', '00:01:02', 'x'.repeat(256)],
    ['sage-unicode-long', '00:01:03', 'x'.repeat(255) + '\u{1F680}'],
    ['sage-unicode-limit', '00:01:04', 'x'.repeat(254) + '\u{1F680}'],
  ].map(([event_id, time, value]) => ({
    '@timestamp': `2026-02-23T${time}.000Z`, event_id, fixture: tag, [field]: value,
  })),
};

export const inferredMultiFieldFixture = {
  ...multiFieldFixture,
  index: 'logs',
  inferMultiFields: true,
  extraFieldTypes: { [field]: { type: 'text', fields: { keyword: { type: 'keyword' } } } },
};

export async function prepareMultiField(backend, kibana, victorialogs, fixture) {
  if (victorialogs) {
    if (!fixture.inferMultiFields) await defineLogMappings(backend, fixture);
    await seedVictoriaLogs(victorialogs, fixture);
  } else {
    await seedElasticsearch(backend, fixture);
  }
  const caps = await waitUntil(`${backend} multi-field capabilities`, 70_000, async () => {
    const response = await request(backend, `/${fixture.index}/_field_caps?fields=${field},${keyword}`);
    assert.equal(response.fields[field]?.text?.searchable, true, 'primary text field must be searchable');
    assert.equal(response.fields[field]?.text?.aggregatable, false, 'primary text field must not be aggregatable');
    assert.equal(response.fields[keyword]?.keyword?.aggregatable, true, 'keyword multi-field must be aggregatable');
    return response;
  });
  await request(kibana, '/api/data_views/data_view', {
    method: 'POST',
    headers: { 'kbn-xsrf': 'compatibility-test' },
    body: { override: true, data_view: {
      id: fixture.dataViewID, name: fixture.dataViewID, title: fixture.index, timeFieldName: '@timestamp',
    } },
  });
  return caps;
}

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const resultOptions = { requireCompletedSearch: true };
const waitForIDs = (page, searches, first, label, expected) =>
  waitForResults(page, { total: expected.length, ids: expected }, label, searches, first, resultOptions);

async function openTopValues(page) {
  await subject(page, `field-${field}`).click();
  const popover = subject(page, 'dscFieldStats-topValues');
  await popover.waitFor({ state: 'visible' });
  return waitUntil('sage_env top values', 12_000, async () => {
    const values = await subject(popover, 'dscFieldStats-topValues-formattedFieldValue').allInnerTexts();
    const percentages = await subject(popover, 'dscFieldStats-topValues-formattedPercentage').allInnerTexts();
    assert.deepEqual(values, [environment, regression]);
    assert.deepEqual(percentages, ['66.7%', '33.3%']);
    const footer = await subject(page, 'dscFieldStats-statsFooter').innerText({ timeout: 1000 });
    assert.match(footer, /Calculated from 3 records\./);
    return { values, percentages, footer };
  });
}

function hasValueFilter(clause) {
  return Object.entries(clause ?? {}).some(([operator, argument]) =>
    ['match_phrase', 'term'].includes(operator) && (argument[keyword]?.value ?? argument[keyword]) === environment);
}

export async function discoverMultiField({ context, kibana, fixture, fieldCaps }) {
  const page = await context.newPage();
  const searches = recordSearches(page, { recordAggregations: true });
  const url = discoverURL(kibana, fixture);
  const evidence = { url, fieldCaps, searches, checks: [] };
  try {
    for (const [action, branch, expected] of [
      ['plus', 'filter', ['sage-2', 'sage-1']],
      ['minus', 'must_not', ['sage-regress']],
    ]) {
      const check = { action, expected };
      evidence.checks.push(check);
      const initial = searches.length;
      await page.goto(url, { waitUntil: 'domcontentloaded' });
      await waitForIDs(page, searches, initial, 'unfiltered sage_env', ids);
      check.topValues = await openTopValues(page);
      const filtered = searches.length;
      await subject(page, `${action}-${field}-${environment}`).click();
      check.results = await waitForIDs(page, searches, filtered, action, expected);
      check.dsl = documentQueries(searches.slice(filtered));
      assert.ok(check.dsl.some(({ bool }) => bool?.[branch]?.some(hasValueFilter)),
        `expected exact filter on ${keyword} in ${branch}: ${JSON.stringify(check.dsl)}`);
    }

    const extended = { ...fixture, end: extendedEnd };
    const unfiltered = searches.length;
    await page.goto(discoverURL(kibana, extended), { waitUntil: 'domcontentloaded' });
    const allIDs = ['sage-unicode-limit', 'sage-unicode-long', 'sage-limit', 'sage-long', ...ids];
    evidence.extended = await waitForIDs(page, searches, unfiltered, 'include long parent values', allIDs);
    const keywordExists = searches.length;
    await page.goto(discoverURL(kibana, extended, { kql: `${keyword}:*` }), { waitUntil: 'domcontentloaded' });
    evidence.keywordExists = await waitForIDs(page, searches, keywordExists, 'keyword exists with long values',
      fixture.inferMultiFields ? allIDs : ['sage-unicode-limit', 'sage-limit', ...ids]);
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
