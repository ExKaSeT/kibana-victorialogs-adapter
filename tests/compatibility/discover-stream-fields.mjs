import assert from 'node:assert/strict';
import { readBuckets } from './classic-histogram.mjs';
import { addFilter, clearFilters } from './discover-filter-editor.mjs';
import { discoverLoadMore, setDiscoverSettings } from './discover-grid.mjs';
import { discoverURL, documentQueries, readResults, recordSearches, waitForResults } from './discover.mjs';
import { prepareUI, request, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const tag = 'compat-discover-stream-fields';
const date = '2026-03-04';
const field = 'app';
const keyword = 'app.keyword';
const exactSelector = /\{app="KEK"\}/;
const alternativesSelector = /\{app in \("(?:KEK","API|API","KEK")"\)\}/;
const exclusionsSelector = /\{app not_in \("(?:KEK","API|API","KEK")"\)\}/;
const subject = (scope, name) => scope.locator('[data-test-subj~="' + name + '"]');

function event(event_id, time, app, _msg = 'ready') {
  return { '@timestamp': date + 'T' + time + '.000Z', event_id, fixture: tag, _msg, ...(app && { app }) };
}

const matching = Array.from({ length: 14 }, (_, index) => {
  const minute = index < 7 ? '00' : '01';
  return event('stream-kek-' + index, '00:' + minute + ':' + (index + 10), 'KEK', index === 13 ? 'timeout' : 'ready');
});

export const streamFieldsFixture = {
  index: 'logs',
  tag,
  dataViewID: tag,
  start: date + 'T00:00:00.000Z',
  end: date + 'T00:03:00.000Z',
  baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
  extraFieldTypes: { _msg: 'text', app: { type: 'keyword', fields: { keyword: { type: 'keyword' } } } },
  portableFieldTypes: ['app'],
  streamFields: ['fixture', 'app'],
  events: [
    ...matching,
    event('stream-api', '00:01:55', 'API', 'timeout'),
    event('stream-lower', '00:01:56', 'kek'),
    event('stream-worker', '00:01:57', 'KEK-worker'),
    event('stream-missing', '00:01:58'),
  ],
};

export async function prepareStreamFields(backend, kibana, victorialogs, fixture) {
  if (victorialogs) assert.ok(process.env.COMPAT_VL_TRAFFIC_URL, 'The VictoriaLogs traffic Compose override is required');
  await prepareUI(backend, kibana, victorialogs, fixture);
  const { fields } = await request(backend, '/' + fixture.index + '/_field_caps?fields=app,app.keyword');
  for (const name of [field, keyword]) {
    assert.equal(fields[name]?.keyword?.searchable, true, name + ' must be a searchable keyword');
    assert.equal(fields[name]?.keyword?.aggregatable, true, name + ' must support aggregations');
  }
  return fields;
}

function descendingIDs(events) {
  return events.toSorted((a, b) => b['@timestamp'].localeCompare(a['@timestamp'])).map(({ event_id }) => event_id);
}

function bucketsOf(events) {
  const counts = {};
  for (const row of events) {
    const minute = row['@timestamp'].slice(0, 16) + ':00.000Z';
    counts[minute] = (counts[minute] ?? 0) + 1;
  }
  return Object.entries(counts).sort().map(([time, count]) => ({ time, count }));
}

function assertSelector(label, requests, selector) {
  const reads = requests.filter(({ path, query }) => path === '/select/logsql/query' && query);
  const docs = reads.filter(({ query }) => !/\|\s*stats\b/.test(query));
  assert.ok(docs.length, label + ' must issue a VictoriaLogs document read');
  for (const { query } of reads) {
    assert.doesNotMatch(query, /\|\s*(?:copy|delete)\b/, label + ': ' + query);
    assert.doesNotMatch(query, /\bapp\.keyword\b/, label + ' must read the source field: ' + query);
    if (selector === exclusionsSelector && !query.includes(' | ')) {
      assert.match(query, /^NOT app:in\((?:"KEK","API"|"API","KEK")\)$/);
    } else if (selector) assert.match(query.split('|')[0], selector, label + ' must select the stream before the pipelines');
    else assert.doesNotMatch(query.split('|')[0], /\{app\b/, label + ' must use an ordinary row filter');
  }
}

async function openTopValues({ page, searches, traffic }, expectedBuckets, expectedPercentages, selector) {
  const first = searches.length;
  const firstBackend = traffic ? (await trafficRequests(traffic)).length : 0;
  const available = page.getByRole('group', { name: /^Available fields/ });
  await subject(available, 'field-app').click();
  const popover = subject(page, 'dscFieldStats-topValues');
  const evidence = await waitUntil('app top values', 15_000, async () => {
    const values = await subject(popover, 'dscFieldStats-topValues-formattedFieldValue').allInnerTexts();
    const percentages = await subject(popover, 'dscFieldStats-topValues-formattedPercentage').allInnerTexts();
    assert.deepEqual(values, expectedBuckets.map(([key]) => key));
    assert.deepEqual(percentages, expectedPercentages);
    const request = searches.slice(first).flatMap(({ body }) => body?.batch ?? [])
      .map(({ request }) => request.params.body.aggs?.sample?.aggs?.top_values?.terms)
      .find(Boolean);
    assert.equal(request?.field, 'app', 'Top values should aggregate the primary app field');
    const buckets = searches.slice(first).flatMap(({ aggregations }) => aggregations ?? [])
      .find(({ sample }) => sample?.top_values)?.sample.top_values.buckets;
    const counts = (buckets ?? []).map(({ key, doc_count }) => [key, doc_count]);
    assert.deepEqual(counts, expectedBuckets);
    return { values, percentages, counts: Object.fromEntries(counts), request };
  });
  if (traffic) {
    const reads = (await trafficRequests(traffic)).slice(firstBackend);
    const sampled = reads.filter(({ path, query }) => path === '/select/logsql/query' &&
      /\| sort by \(_time desc, _stream_id, _msg, _id\) limit \d+ \| stats /.test(query));
    assert.equal(sampled.length, 1, 'app Top values must sample once: ' + JSON.stringify(reads));
    const [{ query }] = sampled;
    assert.match(query, /\| stats by \((?:app|"app")\)/, 'Top values must group by the source field');
    assert.doesNotMatch(query, /\bapp\.keyword\b|\|\s*(?:copy|delete)\b/, query);
    if (selector) assert.match(query.split(' | ', 1)[0], selector, 'Top values must select the stream before sampling');
    evidence.victoriaTraffic = sampled;
  }
  return evidence;
}

const isKEK = ({ app }) => app === 'KEK';
const isOneOf = ({ app }) => app === 'KEK' || app === 'API';
const hasApp = ({ app }) => app !== undefined;
const inverse = (predicate) => (row) => !predicate(row);

function actions(page) {
  const edit = (operator, values) => (beforeSubmit) =>
    addFilter(page, { operator, field, values }, beforeSubmit);
  const clickValue = (sign) => async (beforeSubmit) => {
    await beforeSubmit();
    await subject(page, sign + '-app-KEK').click();
  };
  return [
    ['Top values +', clickValue('plus'), isKEK, exactSelector],
    ['Top values −', clickValue('minus'), inverse(isKEK)],
    ['app IS KEK', edit('is', 'KEK'), isKEK, exactSelector],
    ['app IS ONE OF KEK, API', edit('is one of', ['KEK', 'API']), isOneOf, alternativesSelector],
    ['app IS NOT KEK', edit('is not', 'KEK'), inverse(isKEK)],
    ['app IS NOT ONE OF KEK, API', edit('is not one of', ['KEK', 'API']), inverse(isOneOf), exclusionsSelector],
    ['app EXISTS', edit('exists'), hasApp],
    ['app DOES NOT EXIST', edit('does not exist'), inverse(hasApp)],
  ];
}

const kqlChecks = [
  ['app: "KEK"', isKEK, exactSelector],
  ['app.keyword: "KEK"', isKEK, exactSelector],
  ['app: (KEK OR API)', isOneOf, alternativesSelector],
  ['app.keyword:*', hasApp],
  ['app.keyword: KEK*', ({ app }) => app?.startsWith('KEK')],
  ['app: "KEK" AND app.keyword: KEK*', isKEK, exactSelector],
  ['app.keyword: "KEK" OR _msg: "timeout"', (row) => isKEK(row) || row._msg === 'timeout'],
  ['NOT app.keyword: "KEK"', inverse(isKEK)],
];

async function observe(env, label, action, select, selector) {
  const { page, fixture, searches, evidence, traffic } = env;
  const events = fixture.events.filter(select);
  let first, firstBackend;
  const check = { label, expected: { total: events.length, ids: descendingIDs(events) } };
  evidence.checks.push(check);
  await action(async () => {
    first = searches.length;
    if (traffic) firstBackend = (await trafficRequests(traffic)).length;
  });
  check.results = await waitForResults(page, check.expected, label, searches, first, { requireCompletedSearch: true });
  check.buckets = await readBuckets(searches, first, bucketsOf(events));
  check.dsl = documentQueries(searches.slice(first));
  assert.ok(check.dsl.length, label + ' must issue a document search');
  if (traffic) {
    check.victoriaTraffic = (await trafficRequests(traffic)).slice(firstBackend);
    assertSelector(label, check.victoriaTraffic, selector);
    if (selector) {
      assert.ok(check.victoriaTraffic.some(({ query }) => /\|\s*stats by \(_time/.test(query) &&
        selector.test(query.split(' | ', 1)[0])), label + ' must aggregate within the selected stream');
    }
    if (label.startsWith('_msg IS NOT')) {
      assert.ok(check.victoriaTraffic.some(({ query }) => /NOT .*"?_msg"?:"timeout"/.test(query)));
    }
  }
}

async function checkFilters(env, url) {
  const { page, fixture, searches, evidence } = env;
  const ids = descendingIDs(fixture.events);
  await page.goto(url, { waitUntil: 'domcontentloaded' });
  await waitForResults(page, { total: ids.length, ids }, 'unfiltered stream fixture', searches, 0);
  await readBuckets(searches, 0, bucketsOf(fixture.events));
  for (const args of actions(page)) {
    if (args[0].startsWith('Top values')) {
      evidence.topValues ??= [];
      evidence.topValues.push(await openTopValues(env,
        [['KEK', 14], ['API', 1], ['KEK-worker', 1], ['kek', 1]], ['82.4%', '5.9%', '5.9%', '5.9%']));
    }
    await observe(env, ...args);
    const first = searches.length;
    await clearFilters(page, searches, ids);
    await readBuckets(searches, first, bucketsOf(fixture.events));
  }
  await observe(env, 'app IS KEK before message exclusion', (beforeSubmit) => addFilter(page, {
    operator: 'is', field, values: 'KEK',
  }, beforeSubmit), isKEK, exactSelector);
  await observe(env, '_msg IS NOT timeout after app IS KEK', (beforeSubmit) => addFilter(page, {
    operator: 'is not', field: '_msg', values: 'timeout',
  }, beforeSubmit), (row) => isKEK(row) && row._msg !== 'timeout', exactSelector);
  const first = searches.length;
  await clearFilters(page, searches, ids);
  await readBuckets(searches, first, bucketsOf(fixture.events));
  const input = subject(page, 'queryInput');
  assert.match(await input.getAttribute('placeholder'), /\bKQL\b/);
  for (const [kql, select, selector] of kqlChecks) {
    evidence.stage = kql;
    await observe(env, kql, async (beforeSubmit) => {
      await input.fill(kql);
      await beforeSubmit();
      await subject(page, 'querySubmitButton').click();
    }, select, selector);
    if (selector === alternativesSelector) {
      evidence.topValues.push(await openTopValues(env,
        [['KEK', 14], ['API', 1]], ['93.3%', '6.7%'], selector));
      await page.keyboard.press('Escape');
    }
  }
}

async function checkLoadMore(options) {
  const fixture = { ...options.fixture, events: options.fixture.events.filter(isKEK) };
  const page = await discoverLoadMore({
    ...options, fixture, discoverOptions: { kql: 'app.keyword: "KEK"', interval: 'm' }, recordAggregations: true,
  });
  try {
    page.buckets = await readBuckets(page.searches, 0, bucketsOf(fixture.events));
    if (options.victoriaTraffic) {
      for (const [label, { requests }] of Object.entries(page.victoriaTraffic)) {
        assertSelector(label, requests, exactSelector);
      }
    }
    return page;
  } catch (error) {
    error.evidence = page;
    throw error;
  }
}

export async function discoverStreamFields(options) {
  const { context, kibana, fixture, fieldCaps, victoriaTraffic } = options;
  const page = await context.newPage();
  const url = discoverURL(kibana, fixture, { interval: 'm' });
  const searches = recordSearches(page, { recordAggregations: true });
  const evidence = { url, fieldCaps, searches, checks: [], stage: 'filters' };
  let restore;
  try {
    await page.setViewportSize({ width: 1200, height: 2000 });
    restore = await setDiscoverSettings(context, kibana, {
      'discover:sampleSize': 500,
      'discover:sampleRowsPerPage': 25,
      'discover:rowHeightOption': 0,
    });
    await checkFilters({ page, fixture, searches, evidence, traffic: victoriaTraffic }, url);
    await page.close();
    evidence.stage = 'Load more';
    evidence.pagination = await checkLoadMore(options);
    return evidence;
  } catch (error) {
    if (!page.isClosed()) evidence.actual = await readResults(page).catch(() => null);
    if (error.evidence) evidence.pagination = error.evidence;
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
    await restore?.();
  }
}
