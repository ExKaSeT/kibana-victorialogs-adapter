import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { measureKeywordRewrite, seedBenchmark } from './keyword-rewrite-measure.mjs';
import { ndjson, rawRequest, request, seedElasticsearch, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const adapter = 'http://adapter:9200';
const elasticsearch = 'http://elasticsearch:9200';
const oldAdapter = 'http://adapter-baseline:9200';
const victorialogs = 'http://victorialogs:9428';
const traffic = process.env.COMPAT_VL_TRAFFIC_URL ?? 'http://vl-traffic:8080';
const inferred = 'compat-keyword-inferred';
const declared = 'compat-keyword-declared';
const physicalIndex = 'compat-keyword-physical';
const start = '2026-03-08T00:00:00.000Z';
const end = '2026-03-08T00:01:00.000Z';
const long = 'a'.repeat(300) + '😀'.repeat(130) + ' exact';
const longPrefix = long + ' suffix';
const componentKeyword = 'component.keyword';
const timeSort = [{ '@timestamp': 'asc' }, { _doc: 'asc' }];
const doc = (event_id, seconds, fields) => ({
  _id: event_id, event_id, _time: `2026-03-08T00:00:0${seconds}.000Z`, ...fields,
});
const events = [
  doc('long', 1, { component: long, physical: 'root', 'physical.keyword': 'actual', mixed: 'root', 'mixed.keyword': 'physical', env: 'prod', 'env.keyword': 'dev', app: 'KEK' }),
  doc('longer', 2, { component: longPrefix, physical: 'actual', 'physical.keyword': 'other', mixed: 'physical', 'mixed.keyword': 'other', env: 'prod-eu', 'env.keyword': 'prod', app: 'KEK' }),
  doc('lower', 3, { component: long.slice(0, -5) + 'eXaCt', app: 'kek' }),
  doc('missing', 4, { message: 'prod ready' }),
  doc('empty', 5, { component: '' }),
];

function search(index, body) {
  return request(adapter, `/${index}/_search`, { method: 'POST', body });
}

const query = (...conditions) => ({ bool: { filter: [{ range: { '@timestamp': { gte: start, lt: end } } }, ...conditions] } });

async function measured(action, { noReads = false } = {}) {
  const offset = (await trafficRequests(traffic)).length;
  const response = await action();
  const requests = (await trafficRequests(traffic)).slice(offset).filter(({ path }) => path === '/select/logsql/query');
  if (noReads) assert.deepEqual(requests, [], 'An impossible search must skip VictoriaLogs');
  else assert.ok(requests.length, 'Expected recorded query to VictoriaLogs');
  return { response, requests };
}

function checkResults(response, ids, total = ids.length) {
  assert.deepEqual(response.hits.hits.map(({ _id }) => _id), ids);
  assert.deepEqual(response.hits.total, { value: total, relation: 'eq' });
}

async function ingestFixture() {
  const lookup = async () => {
    const params = new URLSearchParams({ query: '* | fields event_id', start, end });
    const data = await rawRequest(victorialogs, '/select/logsql/query?' + params);
    assert.ok(data.ok, data.text);
    return data.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line).event_id).sort();
  };
  if ((await lookup()).length === 0) {
    const data = await rawRequest(victorialogs, '/insert/jsonline?_stream_fields=app', {
      method: 'POST', body: ndjson(events), headers: { 'content-type': 'application/x-ndjson' },
    });
    assert.ok(data.ok, data.text);
  }
  await waitUntil('keyword REST fixture', 25_000, async () =>
    assert.deepEqual(await lookup(), events.map(({ event_id }) => event_id).sort()));
}

const keyword = { type: 'keyword' };
const textWithKeyword = { type: 'text', fields: { keyword } };
const declarations = {
  component: textWithKeyword, physical: keyword, 'physical.keyword': keyword,
  mixed: textWithKeyword, env: textWithKeyword, message: { type: 'text' },
};

async function seedReference() {
  await seedElasticsearch(elasticsearch, {
    index: declared,
    events: events.map(({ event_id, _time, component, app }) => ({ event_id, '@timestamp': _time, component, app })),
    baseFieldTypes: { '@timestamp': 'date', event_id: keyword, component: textWithKeyword, app: keyword },
  });
}

function reference(body) {
  const original = body.sort === timeSort ? { ...body, sort: timeSort.slice(0, 1) } : body;
  return request(elasticsearch, `/${declared}/_search`, { method: 'POST', body: original });
}

async function checkMappings() {
  const invalid = { properties: { component: { type: 'text', fields: { keyword: { type: 'keyword', ignore_above: 5 } } } } };
  const failed = await rawRequest(adapter, '/compat-keyword-invalid', { method: 'PUT', body: { mappings: invalid } });
  assert.equal(failed.status, 400, failed.text);
  assert.match(failed.text, /ignore_above/);

  await request(adapter, '/' + declared, { method: 'PUT', body: { mappings: { properties: declarations } } });
  await request(adapter, '/' + physicalIndex, {
    method: 'PUT', body: { mappings: { properties: { mixed: keyword, 'mixed.keyword': keyword, env: { type: 'text' }, 'env.keyword': keyword } } },
  });
  const update = await rawRequest(adapter, `/${declared}/_mapping`, { method: 'PUT', body: invalid });
  assert.equal(update.status, 400, update.text);
  assert.match(update.text, /ignore_above/);
  const saved = await request(adapter, `/${declared}/_mapping`);
  assert.deepEqual(saved[declared].mappings.properties.component, textWithKeyword);

  const actual = await request(adapter, '/logs/_mapping');
  assert.deepEqual(actual.logs.mappings.properties.component, textWithKeyword);
  assert.equal(actual.logs.mappings.properties.physical.fields, undefined);
  const caps = await request(adapter, '/logs/_field_caps?fields=component,component.keyword,app,app.keyword');
  for (const name of ['component.keyword', 'app', 'app.keyword']) {
    assert.equal(caps.fields[name].keyword.searchable, true, name);
    assert.equal(caps.fields[name].keyword.aggregatable, true, name);
  }
  assert.equal(caps.fields.component.text.searchable, true);
  assert.equal(caps.fields.component.text.aggregatable, false);
  return { failed, update, saved, inferred: actual, caps };
}

function checkSourceFilter(requests, field, operation) {
  for (const { query } of requests) {
    assert.doesNotMatch(query, /\|\s*copy\b|component\.keyword/);
    const expected = operation === 'terms' ? /"?component"?:in\(/ : /"?component"?:="/;
    assert.match(query, expected, `${field}: ${query}`);
  }
}

async function checkExactFilters() {
  const cases = [
    ['term', long, ['long']],
    ['terms', [long, longPrefix], ['long', 'longer']],
    ['match', long, ['long']],
    ['match_phrase', long, ['long']],
  ];
  const evidence = [];
  for (const index of [inferred, declared]) {
    for (const [operation, value, ids] of cases) {
      const field = 'component.keyword';
      const body = { size: 20, track_total_hits: true, sort: timeSort, query: query({ [operation]: { [field]: value } }) };
      const sample = await measured(() => search(index, body));
      const baseline = await reference(body);
      checkResults(sample.response, ids);
      checkResults(baseline, ids);
      checkSourceFilter(sample.requests, field, operation);
      for (const { _source } of sample.response.hits.hits) {
        assert.equal(_source.component, _source.event_id === 'long' ? long : longPrefix);
        assert.equal(_source[field], undefined);
      }
      evidence.push({ index, operation, body, baseline, ...sample });
    }
  }
  const physicalField = 'physical.keyword';
  const physicalBody = { size: 20, query: query({ term: { [physicalField]: 'actual' } }) };
  const physical = await measured(() => search(declared, physicalBody));
  checkResults(physical.response, ['long']);
  assert.ok(physical.requests.every(({ query }) => query.includes(physicalField) && !query.includes(' | copy ')));
  assert.equal(physical.response.hits.hits[0]._source[physicalField], 'actual');
  return { evidence, physical };
}

function checkDirect(requests, field, expression) {
  for (const { query } of requests) {
    assert.doesNotMatch(query, /\|\s*(?:copy|delete)\b/);
    if (field) assert.ok(!query.includes(field), query);
  }
  assert.ok(requests.some(({ query }) => expression.test(query)), JSON.stringify(requests));
}

async function checkComposedFilters() {
  const wildcard = { wildcard: { [componentKeyword]: { value: long + '*' } } };
  const exact = { term: { [componentKeyword]: long } };
  const exists = { exists: { field: componentKeyword } };
  const cases = [
    ['exists', [exists], ['long', 'longer', 'lower', 'empty'], /"component":\*/, ['long', 'longer', 'lower']],
    ['wildcard', [wildcard], ['long', 'longer'], /"component":~"\^/],
    ['and-primary-and-virtual', [wildcard, { match: { component: 'suffix' } }], ['longer'], /\bAND\b/],
    ['mixed-or', [{ bool: { should: [exact, { term: { event_id: 'missing' } }] } }], ['long', 'missing'], /\bOR\b/],
    ['negative', [{ bool: { must_not: exact } }], ['longer', 'lower', 'missing', 'empty'], /\bNOT\b/],
    ['negative-exists', [{ bool: { must_not: exists } }], ['missing'], /\bNOT\b/, ['missing', 'empty']],
    ['empty-exact', [{ term: { [componentKeyword]: '' } }], ['empty'], null, []],
    ['empty-terms', [{ terms: { [componentKeyword]: [''] } }], ['empty'], null, []],
    ['mixed-terms', [{ terms: { [componentKeyword]: ['', long] } }], ['long', 'empty'], /"?component"?:in\(/, ['long']],
    ['case-sensitive', [{ match: { component: 'exact' } }], ['long', 'longer', 'lower'],
      /"component":"exact"/, ['long', 'longer']],
    ['negative-case-sensitive', [{ bool: { must_not: { match_phrase: { component: 'exact' } } } }], ['missing', 'empty'],
      /NOT .*"component":"exact"/, ['lower', 'missing', 'empty']],
  ];
  const evidence = [];
  for (const [name, conditions, ids, expression, candidateIDs = ids] of cases) {
    const body = { size: 20, track_total_hits: true, sort: timeSort, query: query(...conditions) };
    const baseline = await reference(body);
    checkResults(baseline, ids);
    for (const index of [inferred, declared]) {
      const sample = await measured(() => search(index, body), { noReads: expression === null });
      checkResults(sample.response, candidateIDs);
      if (expression) checkDirect(sample.requests, componentKeyword, expression);
      for (const { query } of sample.requests) assert.doesNotMatch(query, /json_array_contains_any/);
      for (const { _source } of sample.response.hits.hits) {
        const original = events.find(({ event_id }) => event_id === _source.event_id);
        assert.equal(_source.component, original.component === '' ? undefined : original.component);
        assert.equal(_source[componentKeyword], undefined);
      }
      evidence.push({ index, name, body, baseline, ...sample });
    }
  }
  return evidence;
}

async function checkMixedMappings() {
  const body = {
    size: 20, track_total_hits: true, sort: timeSort,
    query: query({ term: { 'mixed.keyword': 'physical' } }),
  };
  const evidence = [];
  for (const [index, ids, expression] of [
    [declared, ['longer'], /"mixed":="physical"/],
    [physicalIndex, ['long'], /mixed\.keyword:?/],
    [[declared, physicalIndex].join(','), ['long'], /mixed\.keyword:?/],
  ]) {
    const sample = await measured(() => search(index, body));
    checkResults(sample.response, ids);
    checkDirect(sample.requests, null, expression);
    evidence.push({ index, body, ...sample });
  }
  return evidence;
}

async function checkDefaultKeywordField() {
  const body = {
    size: 20, track_total_hits: true, sort: timeSort, query: query({ multi_match: { query: 'prod' } }),
  };
  const cases = [
    ['virtual', declared, 'env.keyword', ['long'], '("env":="prod")'],
    ['mixed', declared, ['env.keyword', 'message'], ['long', 'missing'], '("env":="prod" OR "message":"prod")'],
    ['physical', physicalIndex, 'env.keyword', ['longer'], '("env.keyword":"prod")'],
    ['reset', declared, null, ['long', 'longer', 'missing'], '(*:"prod")'],
  ];
  const evidence = [];
  for (const [name, index, setting, ids, filter] of cases) {
    await request(adapter, `/${index}/_settings`, {
      method: 'PUT', body: { 'index.query.default_field': setting },
    });
    const sample = await measured(() => search(index, body));
    checkResults(sample.response, ids);
    for (const { query } of sample.requests) {
      assert.ok(query.includes(filter), query);
      assert.doesNotMatch(query, /\|\s*copy\b/);
    }
    evidence.push({ name, index, setting, body, ...sample });
  }
  return evidence;
}

const bucketPairs = ({ buckets }) => buckets.map(({ key, doc_count }) => [key, doc_count]);

async function checkStreamAggregations() {
  const streamBody = {
    size: 20, query: query(
      { match_phrase: { 'app.keyword': 'KEK' } }, { term: { [componentKeyword]: long } },
    ),
  };
  const stream = await measured(() => search(inferred, streamBody));
  checkResults(stream.response, ['long']);
  checkSourceFilter(stream.requests, componentKeyword, 'term');
  assert.ok(stream.requests.every(({ query }) => query.startsWith('{app="KEK"}')), JSON.stringify(stream.requests));
  const terms = (field) => ({ terms: { field, order: { _key: 'asc' } } });
  const count = (field) => ({ value_count: { field } });
  const aggregateBody = {
    size: 0, track_total_hits: true,
    query: query({ match_phrase: { 'app.keyword': 'KEK' } }),
    aggs: {
      tags: terms(componentKeyword),
      values: count(componentKeyword),
      root_tags: terms('component'),
      root_values: count('component'),
    },
  };
  const aggregate = await measured(() => search(inferred, aggregateBody));
  const { root_tags, root_values, tags, values } = aggregate.response.aggregations;
  checkResults(aggregate.response, [], 2);
  assert.deepEqual(bucketPairs(tags), [[long, 1], [longPrefix, 1]]);
  assert.deepEqual(bucketPairs(root_tags), bucketPairs(tags));
  assert.equal(values.value, 2);
  assert.deepEqual(root_values, values);
  checkDirect(aggregate.requests, componentKeyword, /\|\s*stats by \("?component"?\)/);
  checkDirect(aggregate.requests, 'app.keyword', /count\("?component"?\)/);
  assert.ok(aggregate.requests.every(({ query }) => query.startsWith('{app="KEK"}')), JSON.stringify(aggregate.requests));
  const baseline = await reference({
    ...aggregateBody,
    query: query({ term: { app: 'KEK' } }),
    aggs: { tags: terms(componentKeyword), values: count(componentKeyword) },
  });
  assert.deepEqual(baseline.hits.total, aggregate.response.hits.total);
  assert.deepEqual(bucketPairs(baseline.aggregations.tags), bucketPairs(tags));
  assert.deepEqual(baseline.aggregations.values, values);
  return { streamBody, stream, aggregateBody, aggregate, baseline };
}

const report = {
  variant: 'adapter-specific', revision: process.env.COMPAT_ADAPTER_REVISION,
  baseline: process.env.COMPAT_BASELINE_REVISION, baselineImage: process.env.COMPAT_BASELINE_IMAGE,
  project: process.env.COMPOSE_PROJECT, victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE,
};
const folder = join('/artifacts', new Date().toISOString().replaceAll(':', '-'));
try {
  const restOnly = process.argv.includes('--rest-only');
  await waitUntil('keyword REST services', 35_000, async () => {
    for (const url of [adapter, elasticsearch, ...(restOnly ? [] : [oldAdapter])]) assert.ok((await rawRequest(url, '/')).ok, url);
    await trafficRequests(traffic);
  });
  await ingestFixture();
  await seedReference();
  if (!restOnly) await seedBenchmark(victorialogs);
  report.mappings = await checkMappings();
  report.exact = await checkExactFilters();
  report.composed = await checkComposedFilters();
  report.mixed = await checkMixedMappings();
  report.defaultKeyword = await checkDefaultKeywordField();
  report.stream = await checkStreamAggregations();
  if (!restOnly) await measureKeywordRewrite({ adapter, oldAdapter, traffic, report });
  report.status = 'passed';
} catch (error) {
  report.status = 'failed';
  report.error = error.stack;
  console.error(error.stack);
  process.exitCode = 1;
} finally {
  await mkdir(folder, { recursive: true });
  const file = join(folder, 'keyword-rewrite-rest.json');
  await writeFile(file, JSON.stringify(report, null, 2) + '\n');
  console.log(file.replace('/artifacts', 'var/compatibility'));
}
