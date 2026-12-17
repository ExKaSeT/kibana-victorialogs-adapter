import assert from 'node:assert/strict';
import { discoverURL, documentQueries, readResults, recordSearches, waitForResults } from './discover.mjs';
import { defineLogMappings, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const field = 'container.labels.sage_env';
const keyword = field + '.keyword';
const tag = 'compat-discover-sage-env';
const environment = 'perf-2-env';
const regression = 'perf-regress-2-env';
const longASCII = 'x'.repeat(257);
const longUnicode = 'x'.repeat(255) + '\u{1F680}';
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
      sage_env: { type: 'text', fields: { keyword: { type: 'keyword' } } },
    } } } },
  },
  events: [
    ['sage-1', '00:00:01', environment],
    ['sage-regress', '00:00:02', regression],
    ['sage-2', '00:00:03', environment],
    ['sage-long', '00:01:01', longASCII],
    ['sage-limit', '00:01:02', 'x'.repeat(256)],
    ['sage-unicode-long', '00:01:03', longUnicode],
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
  const caps = await waitUntil(`${backend} multi-field capabilities`, victorialogs && fixture.inferMultiFields ? 330_000 : 70_000, async () => {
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

async function openTopValues(page, searches) {
  const first = searches.length;
  const available = page.getByRole('group', { name: /^Available fields/ });
  await subject(available, `field-${field}`).click();
  const popover = subject(page, 'dscFieldStats-topValues');
  await popover.waitFor({ state: 'visible' });
  return waitUntil('sage_env top values', 12_000, async () => {
    const values = await subject(popover, 'dscFieldStats-topValues-formattedFieldValue').allInnerTexts();
    const percentages = await subject(popover, 'dscFieldStats-topValues-formattedPercentage').allInnerTexts();
    assert.deepEqual(values, [environment, regression]);
    assert.deepEqual(percentages, ['66.7%', '33.3%']);
    const footer = await subject(page, 'dscFieldStats-statsFooter').innerText({ timeout: 1000 });
    assert.match(footer, /Calculated from 3 records\./);
    const requests = searches.slice(first);
    const terms = requests.flatMap(({ body }) => body?.batch ?? [])
      .map(({ request }) => request.params.body.aggs?.sample?.aggs?.top_values?.terms)
      .find(Boolean);
    assert.equal(terms?.field, keyword);
    const buckets = requests.flatMap(({ aggregations }) => aggregations ?? [])
      .find(({ sample }) => sample?.top_values)?.sample.top_values.buckets;
    const counts = (buckets ?? []).map(({ key, doc_count }) => ({ key, doc_count }));
    assert.deepEqual(counts, [{ key: environment, doc_count: 2 }, { key: regression, doc_count: 1 }]);
    return { values, percentages, footer, terms, counts };
  });
}

function hasValueFilter(clause) {
  return Object.entries(clause ?? {}).some(([operator, argument]) =>
    ['match_phrase', 'term'].includes(operator) && (argument[keyword]?.value ?? argument[keyword]) === environment);
}

async function readTraffic(traffic, first) {
  return (await trafficRequests(traffic)).slice(first).filter(({ path, query }) =>
    path === '/select/logsql/query' && query);
}

function assertSourceTraffic(reads, label) {
  assert.ok(reads.length, label + ' must issue a VictoriaLogs query');
  for (const { query } of reads) {
    assert.doesNotMatch(query, /\|\s*(?:copy|delete)\b/, label + ': ' + query);
    assert.ok(!query.includes(keyword), label + ' must read the source field: ' + query);
  }
}

async function readExactTraffic(traffic, first, values) {
  const reads = await readTraffic(traffic, first);
  const documents = reads.filter(({ query }) => !/\|\s*stats\b/.test(query));
  const exact = values.map((value) => JSON.stringify(field) + ':=' + JSON.stringify(value));
  assert.ok(documents.some(({ query }) => {
    const filter = query.split(' | ', 1)[0];
    return exact.every((condition) => filter.includes(condition));
  }), 'expected an initial exact filter on ' + field + ': ' + JSON.stringify(reads));
  assertSourceTraffic(reads, 'exact document filter');
  return reads;
}

export async function discoverMultiField({ context, kibana, fixture, fieldCaps, victoriaTraffic }) {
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
      const firstTopRead = victoriaTraffic ? (await trafficRequests(victoriaTraffic)).length : 0;
      check.topValues = await openTopValues(page, searches);
      if (victoriaTraffic) check.topValues.victoriaTraffic = await readTraffic(victoriaTraffic, firstTopRead);
      const filtered = searches.length;
      const firstRead = victoriaTraffic ? (await trafficRequests(victoriaTraffic)).length : 0;
      await subject(page, `${action}-${field}-${environment}`).click();
      check.results = await waitForIDs(page, searches, filtered, action, expected);
      check.dsl = documentQueries(searches.slice(filtered));
      assert.ok(check.dsl.some(({ bool }) => bool?.[branch]?.some(hasValueFilter)),
        `expected exact filter on ${keyword} in ${branch}: ${JSON.stringify(check.dsl)}`);
      if (victoriaTraffic) check.victoriaTraffic = await readExactTraffic(victoriaTraffic, firstRead, [environment]);
    }

    const extended = { ...fixture, end: extendedEnd };
    const unfiltered = searches.length;
    await page.goto(discoverURL(kibana, extended), { waitUntil: 'domcontentloaded' });
    const allIDs = ['sage-unicode-limit', 'sage-unicode-long', 'sage-limit', 'sage-long', ...ids];
    evidence.extended = await waitForIDs(page, searches, unfiltered, 'include long parent values', allIDs);
    const keywordExists = searches.length;
    const firstExistsRead = victoriaTraffic ? (await trafficRequests(victoriaTraffic)).length : 0;
    await page.goto(discoverURL(kibana, extended, { kql: `${keyword}:*` }), { waitUntil: 'domcontentloaded' });
    evidence.keywordExists = await waitForIDs(page, searches, keywordExists, 'keyword exists with long values', allIDs);
    evidence.keywordExists.dsl = documentQueries(searches.slice(keywordExists));
    if (victoriaTraffic) evidence.keywordExists.victoriaTraffic = await readTraffic(victoriaTraffic, firstExistsRead);

    const exact = searches.length;
    const firstRead = victoriaTraffic ? (await trafficRequests(victoriaTraffic)).length : 0;
    const kql = `${keyword}: ("${longASCII}" OR "${longUnicode}")`;
    await page.goto(discoverURL(kibana, extended, { kql }), { waitUntil: 'domcontentloaded' });
    evidence.keywordExact = await waitForIDs(page, searches, exact, 'exact long keyword values', [
      'sage-unicode-long', 'sage-long',
    ]);
    evidence.keywordExact.dsl = documentQueries(searches.slice(exact));
    if (victoriaTraffic) {
      evidence.keywordExact.victoriaTraffic = await readExactTraffic(victoriaTraffic, firstRead, [longASCII, longUnicode]);
      const exists = evidence.keywordExists.victoriaTraffic;
      assertSourceTraffic(exists, 'virtual keyword EXISTS');
      assert.ok(exists.some(({ query }) => !/\|\s*stats\b/.test(query) &&
        query.split(' | ', 1)[0].includes(JSON.stringify(field) + ':*')), JSON.stringify(exists));
      for (const { topValues } of evidence.checks) {
        const reads = topValues.victoriaTraffic;
        assertSourceTraffic(reads, 'virtual keyword Top values');
        const sampled = reads.filter(({ query }) => /\| sort by \(_time desc, _stream_id, _msg, _id\) limit \d+ \| stats /.test(query));
        assert.equal(sampled.length, 1, 'virtual keyword Top values must sample once: ' + JSON.stringify(reads));
        const groups = [field, JSON.stringify(field)].map((name) => ' | stats by (' + name + ')');
        assert.ok(groups.some((group) => sampled[0].query.includes(group)), JSON.stringify(sampled));
      }
    }
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
