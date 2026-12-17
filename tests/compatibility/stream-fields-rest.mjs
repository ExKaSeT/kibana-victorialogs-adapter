import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { ndjson, rawRequest, request, seedElasticsearch, waitUntil } from './fixture.mjs';
import { observeUnsupportedLogPage } from './rest-case.mjs';
import { measureStreamFields } from './stream-fields-measure.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const adapter = 'http://adapter:9200';
const elasticsearch = 'http://elasticsearch:9200';
const victorialogs = 'http://victorialogs:9428';
const traffic = process.env.COMPAT_VL_TRAFFIC_URL ?? 'http://vl-traffic:8080';
const headers = { 'content-type': 'application/x-ndjson' };
const index = 'compat-stream-fields-rest';
const start = '2026-02-07T00:00:00.000Z';
const end = '2026-02-07T00:04:00.000Z';
const timeFilter = { range: { '@timestamp': { gte: start, lt: end } } };
const instant = (s) => new Date(Date.parse(start) + s * 1000).toISOString();
const term = (field, value) => ({ term: { [field]: value } });
const match = (field, value) => ({ match_phrase: { [field]: value } });
const selector = '{app="KEK"}';
const multiSelector = '{app in ("KEK","API")}';
const selected = term('app', 'KEK');
const message = match('_msg', 'timeout');
const either = (...should) => ({ bool: { should, minimum_should_match: 1 } });
const filter = (conditions, must_not = []) => ({ bool: { filter: [timeFilter, ...conditions], must_not } });
const event = (event_id, seconds, app, group, _msg = 'ready') => ({
  event_id, '@timestamp': instant(seconds), ...(app === undefined ? {} : { app }), group, _msg,
});

const events = [
  event('k-early', 10, 'KEK', 'one'),
  event('k-tie-1', 70, 'KEK', 'one'),
  event('k-tie-2', 70, 'KEK', 'two'),
  event('k-late', 130, 'KEK', 'two', 'timeout'),
  event('api', 140, 'API', 'three', 'timeout'),
  event('worker', 150, 'KEK-worker', 'four'),
  event('lower', 160, 'kek', 'five'),
  event('missing', 170, undefined, 'six'),
];
const kekIDs = ['k-early', 'k-late', 'k-tie-1', 'k-tie-2'];
const cases = [
  ['primary', [selected], [], kekIDs, selector],
  ['virtual', [match('app.keyword', 'KEK')], [], kekIDs, selector],
  ['terms', [{ terms: { app: ['KEK', 'API'] } }], [], ['api', ...kekIDs], multiSelector],
  ['should', [either(selected, term('app.keyword', 'API'))], [], ['api', ...kekIDs], multiSelector],
  ['combined', [match('app', 'KEK')], [message], ['k-early', 'k-tie-1', 'k-tie-2'], selector],
  ['mixed-or', [either(selected, message)], [], ['api', ...kekIDs], null],
  ['negative', [], [match('app.keyword', 'KEK')], ['api', 'lower', 'missing', 'worker'], null],
  ['grouped-negative', [], [selected, match('app.keyword', 'API')], ['lower', 'missing', 'worker'], '{app not_in ("KEK","API")}'],
  ['exists', [{ exists: { field: 'app' } }], [], ['api', ...kekIDs, 'lower', 'worker'], null],
  ['virtual-exists', [{ exists: { field: 'app.keyword' } }], [], ['api', ...kekIDs, 'lower', 'worker'], null],
  ['source-filter', [selected, match('group.keyword', 'one')], [], ['k-early', 'k-tie-1'], selector],
];

function observe({ hits, error }) {
  assert.ok(!error, JSON.stringify(error));
  return { ids: hits.hits.map(({ _id }) => _id), total: hits.total };
}

async function native(base, query, tenantHeaders = {}) {
  const params = new URLSearchParams({ query, start, end });
  const result = await rawRequest(base, '/select/logsql/query?' + params, { headers: tenantHeaders });
  assert.ok(result.ok, result.text);
  return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}

async function seedLogs(rows, tenantHeaders = {}, streamFields = 'app') {
  const lookup = () => native(victorialogs, '* | fields event_id', tenantHeaders);
  const existing = (await lookup()).map(({ event_id }) => event_id).sort();
  const ids = rows.map(({ event_id }) => event_id).sort();
  const missing = rows.filter(({ event_id }) => !existing.includes(event_id));
  if (missing.length) {
    const response = await rawRequest(victorialogs, '/insert/jsonline?_stream_fields=' + streamFields, {
      method: 'POST', headers: { ...headers, ...tenantHeaders },
      body: ndjson(missing.map(({ '@timestamp': _time, ...fields }) => ({ _time, _id: fields.event_id, ...fields }))),
    });
    assert.ok(response.ok, response.text);
  }
  await waitUntil('stream REST fixture', 25_000, async () => {
    assert.deepEqual((await lookup()).map(({ event_id }) => event_id).sort(), ids);
    const matching = rows.filter(({ app }) => app === 'KEK').map(({ event_id }) => event_id).sort();
    const indexed = await native(victorialogs, selector + ' | fields event_id', tenantHeaders);
    assert.deepEqual(indexed.map(({ event_id }) => event_id).sort(), matching);
  });
}

function searches(base, target = index) {
  return (body, route = '_search') => request(base, `/${target}/${route}`, { method: 'POST', body });
}

async function measured(action) {
  const before = (await trafficRequests(traffic)).length;
  const response = await action();
  const requests = (await trafficRequests(traffic)).slice(before).filter(({ path }) => path === '/select/logsql/query');
  assert.ok(requests.length, 'Expected recorded adapter request to VictoriaLogs');
  return { response, requests };
}

async function rejectedPage(body, reason) {
  const before = (await trafficRequests(traffic)).length;
  const response = await rawRequest(adapter, `/${index}/_search`, { method: 'POST', body });
  const rejection = observeUnsupportedLogPage(response, reason);
  const requests = (await trafficRequests(traffic)).slice(before).filter(({ path }) => path === '/select/logsql/query');
  assert.deepEqual(requests, [], response.text);
  return { body, rejection, requests };
}

function checkHits(response, ids, total = ids.length) {
  const actual = observe(response);
  assert.deepEqual(actual.ids.toSorted(), ids.toSorted());
  assert.deepEqual(actual.total, { value: total, relation: 'eq' });
  return actual;
}

function checkSelector(requests, expected) {
  assert.ok(requests.length > 0);
  for (const { query } of requests) {
    if (expected) assert.ok(query.startsWith(expected), query);
    else assert.doesNotMatch(query, /^\{app(?:=|\s+(?:not_)?in\s)/);
  }
}

async function checkSearches() {
  const load = searches(adapter);
  const control = searches(elasticsearch);
  const results = [];
  for (const [name, conditions, negative, ids, expected] of cases) {
    const body = { size: 20, track_total_hits: true, query: filter(conditions, negative) };
    const { response, requests } = await measured(() => load(body));
    const baseline = checkHits(await control(body), ids);
    const candidate = checkHits(response, ids);
    if (name === 'grouped-negative') {
      assert.ok(requests.some(r => r.query === 'NOT app:in("KEK","API")'));
      checkSelector(requests.filter(r => r.query.includes(' | stats ')), expected);
    } else checkSelector(requests, expected);
    if (name.startsWith('virtual')) {
      for (const { query } of requests) assert.doesNotMatch(query, /\|\s*(?:copy|delete)\b|app\.keyword/);
    }
    if (name === 'source-filter') {
      assert.ok(requests.every(({ query }) => /"?group"?:="one"/.test(query) && !query.includes(' | copy ')), JSON.stringify(requests));
    }
    results.push({ name, body, baseline, candidate, requests });
  }
  const combined = { size: 20, query: filter([selected], [message]) };
  const asynchronous = await measured(() => load(combined, '_async_search'));
  checkHits(asynchronous.response.response, ['k-early', 'k-tie-1', 'k-tie-2']);
  checkSelector(asynchronous.requests, selector);
  return { results, asynchronous };
}

const sortByTime = (direction) => [
  { '@timestamp': { order: direction, format: 'strict_date_optional_time' } },
  { _doc: direction },
];

async function checkPages() {
  const load = searches(adapter);
  const pages = {};
  for (const direction of ['asc', 'desc']) {
    const body = { size: 2, track_total_hits: true, sort: sortByTime(direction), query: filter([selected]) };
    const samples = [];
    let cursor;
    for (let page = 0; page < 3; page++) {
      const sample = await measured(() => load({ ...body, search_after: cursor }));
      const { hits } = sample.response;
      assert.deepEqual(hits.total, { value: 4, relation: 'eq' });
      checkSelector(sample.requests, selector);
      assert.ok(sample.requests.some(({ limit }) => Number(limit) > 0), JSON.stringify(sample.requests));
      samples.push({ cursor, ...sample, hits: hits.hits.map(({ _id, sort }) => ({ _id, sort })) });
      cursor = hits.hits.at(-1)?.sort;
    }
    const hits = samples.flatMap((sample) => sample.hits);
    assert.deepEqual(hits.map(({ _id }) => _id).sort(), kekIDs);
    assert.deepEqual(samples.map((sample) => sample.hits.length), [2, 2, 0]);
    const ordered = direction === 'asc' ? [10, 70, 70, 130] : [130, 70, 70, 10];
    assert.deepEqual(hits.map(({ sort }) => new Date(sort[0]).toISOString()), ordered.map(instant));
    assert.ok(hits.every(({ sort }) => Number.isSafeInteger(sort[1])));
    pages[direction] = { body, samples };
  }
  const query = filter([selected]);
  const sort = [{ '@timestamp': 'asc' }];
  const offset = await rejectedPage({ size: 2, from: 1, track_total_hits: true, query, sort }, /\bfrom\b/);
  const collapse = await rejectedPage({ size: 10, collapse: { field: 'group' }, query, sort }, /Collapse by "group"/);
  return { pages, offset, collapse };
}

async function checkAggregations() {
  const body = {
    size: 0, track_total_hits: true, query: filter([selected]),
    aggs: {
      selected_apps: { terms: { field: 'app.keyword', min_doc_count: 0, order: { _key: 'asc' } } },
      interval: { date_histogram: { field: '@timestamp', fixed_interval: '1m' } },
      scoped: { filter: term('app', 'API'), aggs: { apps: { terms: { field: 'app.keyword' } } } },
      branches: { filters: { filters: { kek: selected, api: term('app', 'API') } } },
      all_apps: { global: {}, aggs: { apps: { terms: { field: 'app.keyword' } } } },
    },
  };
  const { response, requests } = await measured(() => searches(adapter)(body));
  assert.deepEqual(observe(response), { ids: [], total: { value: 4, relation: 'eq' } });
  const { aggregations: aggs } = response;
  const buckets = ({ buckets }) => Object.fromEntries(buckets.map(({ key, doc_count }) => [key, doc_count]));
  assert.deepEqual(buckets(aggs.selected_apps), { API: 0, KEK: 4, 'KEK-worker': 0, kek: 0 });
  assert.deepEqual(Object.values(buckets(aggs.interval)), [1, 2, 1]);
  assert.equal(aggs.scoped.doc_count, 0);
  assert.deepEqual(buckets(aggs.scoped.apps), {});
  assert.equal(aggs.branches.buckets.kek.doc_count, 4);
  assert.equal(aggs.branches.buckets.api.doc_count, 0);
  assert.equal(aggs.all_apps.doc_count, events.length);
  assert.deepEqual(buckets(aggs.all_apps.apps), { API: 1, KEK: 4, 'KEK-worker': 1, kek: 1 });
  assert.ok(requests.some(({ query }) => query.startsWith(selector) && /\|\s*stats by \("?app"?\)/.test(query)));
  for (const { query } of requests) assert.doesNotMatch(query, /\|\s*(?:copy|delete)\b|app\.keyword/);
  assert.ok(requests.some(({ query }) => !query.includes(selector)));
  const baseline = await searches(elasticsearch)(body);
  assert.deepEqual(observe(baseline), observe(response));
  for (const name of ['selected_apps', 'interval']) {
    assert.deepEqual(buckets(baseline.aggregations[name]), buckets(aggs[name]));
  }
  assert.deepEqual(buckets(baseline.aggregations.all_apps.apps), buckets(aggs.all_apps.apps));
  return { body, response, baseline, requests };
}

async function batchSearch(indices, conditions) {
  const body = ndjson(indices.flatMap((target, i) => [{ index: target }, {
    size: 20, track_total_hits: true, query: filter([conditions[i]]),
  }]));
  const result = await measured(() => request(adapter, '/_msearch', { method: 'POST', body, headers }));
  return { body, ...result };
}

async function checkBatch() {
  const evidence = await batchSearch([index, index, index], [selected, term('app', 'API'), either(selected, message)]);
  const expected = [kekIDs, ['api'], ['api', ...kekIDs]];
  assert.equal(evidence.response.responses.length, expected.length);
  evidence.response.responses.forEach((item, i) => checkHits(item, expected[i]));
  assert.ok(evidence.requests.some(({ query }) => query.includes(selector)));
  assert.ok(evidence.requests.some(({ query }) => query.includes('{app="API"}')));
  assert.ok(evidence.requests.some(({ query }) => /\bOR\b/.test(query) && !query.includes(selector)));
  return evidence;
}

async function checkTenants() {
  const [a, b] = ['compat-tenant-a', 'compat-tenant-b'];
  const literal = 'quoted"\\|.*[]';
  const tenantA = [
    { ...event('tenant-a', 10, 'KEK', 'g'), 'host.name': 'alpha' },
    { ...event('tenant-literal', 20, literal, 'g'), 'host.name': 'beta' },
  ];
  for (const [account, project, rows] of [
    ['35', '1', tenantA],
    ['35', '2', [event('tenant-b', 10, 'KEK', 'g')]],
    // Automatic field discovery uses the default tenant's metadata cache.
    ['0', '0', [event('decoy', 10, 'KEK', 'g'), { ...event('metadata-host-control', 30, 'KEK', 'g'), 'host.name': 'alpha' }]],
  ]) {
    await seedLogs(rows, { AccountID: account, ProjectID: project }, 'app,host.name');
  }
  const direct = [];
  for (const [name, id] of [[a, 'tenant-a'], [b, 'tenant-b']]) {
    const sample = await measured(() => searches(adapter, name)({ size: 20, query: filter([selected]) }));
    checkHits(sample.response, [id]);
    checkSelector(sample.requests, selector);
    direct.push(sample);
  }
  const batch = await batchSearch([a, b, a], [selected, selected, selected]);
  assert.equal(batch.response.responses.length, 3);
  batch.response.responses.forEach((item, i) => checkHits(item, [i === 1 ? 'tenant-b' : 'tenant-a']));
  checkSelector(batch.requests, selector);
  const tenantsSeen = batch.requests.map(({ accountID, projectID }) => [accountID, projectID].join(':'));
  assert.deepEqual(tenantsSeen.filter((value, i) => value !== tenantsSeen[i - 1]), ['35:1', '35:2', '35:1']);
  const special = [];
  for (const [field, value, label] of [['host.name', 'alpha', 'host.name'], ['app.keyword', literal, 'app']]) {
    const body = { size: 20, query: filter([term(field, value)]) };
    const sample = await measured(() => searches(adapter, a)(body));
    checkHits(sample.response, [field === 'host.name' ? 'tenant-a' : 'tenant-literal']);
    checkSelector(sample.requests, `{${label}=${JSON.stringify(value)}}`);
    special.push({ body, ...sample });
  }
  return { direct, batch, special };
}

const mode = process.argv[2] ?? '--rest';
const report = { variant: 'adapter-specific', mode, project: process.env.COMPOSE_PROJECT, revision: process.env.COMPAT_ADAPTER_REVISION, victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE, elasticsearch: process.env.COMPAT_ELASTICSEARCH_IMAGE };
const folder = join('/artifacts', new Date().toISOString().replaceAll(':', '-'));
try {
  assert.ok(['--rest', '--tenants', '--performance', '--ingestion-contract'].includes(mode), `Unknown mode ${mode}`);
  const ready = mode === '--performance' ? [victorialogs] : [adapter, ...(mode === '--rest' ? [elasticsearch] : [])];
  await waitUntil('REST and traffic services', 35_000, async () => {
    for (const base of ready) assert.ok((await rawRequest(base, '/')).ok, base);
    await trafficRequests(traffic);
  });
  if (mode === '--performance' || mode === '--ingestion-contract') {
    await measureStreamFields(traffic, victorialogs, adapter, report);
  } else if (mode === '--tenants') {
    report.tenants = await checkTenants();
  } else {
    await seedLogs(events);
    await seedElasticsearch(elasticsearch, {
      index, events, baseFieldTypes: {
        '@timestamp': 'date', event_id: 'keyword', _msg: 'text',
        app: { type: 'keyword', fields: { keyword: { type: 'keyword' } } },
        group: { type: 'text', fields: { keyword: { type: 'keyword' } } },
      },
    });
    report.search = await checkSearches();
    report.pagination = await checkPages();
    report.aggregations = await checkAggregations();
    report.batch = await checkBatch();
  }
  report.status = 'passed';
} catch (error) {
  report.status = 'failed';
  report.error = error.stack;
  console.error(error.stack);
  process.exitCode = 1;
} finally {
  await mkdir(folder, { recursive: true });
  const file = join(folder, 'stream-fields-' + mode.slice(2) + '.json');
  await writeFile(file, JSON.stringify(report, null, 2) + '\n');
  console.log(file.replace('/artifacts', 'var/compatibility'));
}
