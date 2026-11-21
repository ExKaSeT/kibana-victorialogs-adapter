import assert from 'node:assert/strict';
import { defineLogMappings, ndjson, rawRequest, request, waitUntil } from './fixture.mjs';
import { compareREST } from './rest-case.mjs';

const upstream = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  variant: 'ported',
};
const restSuite = 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test';

export const multiSearchSource = {
  ...upstream,
  file: `${restSuite}/msearch/10_basic.yml`,
  name: 'Basic multi-search',
  note: 'Run in a fresh case-only project. The original empty header searches all indices.',
};

export const fieldCapsSource = {
  ...upstream,
  file: `${restSuite}/field_caps/10_basic.yml`,
  name: 'Get simple field caps; Get field caps with fields in body',
  note: 'Elasticsearch uses the original mappings. VictoriaLogs needs sample events to expose the same field names in its metadata.',
};

const multiDocs = [
  { index: 'index_1', id: '1', foo: 'bar' },
  { index: 'index_1', id: '2', foo: 'baz' },
  { index: 'index_1', id: '3', foo: 'foo' },
  { index: 'index_2', id: '1', foo: 'foo' },
];
const multiTenants = { index_1: 1, index_2: 2, index_3: 3, 'index_*': 4 };
const matchFoo = { query: { match: { foo: 'foo' } } };
const matchAll = { query: { match_all: {} } };
const ndjsonHeaders = { 'content-type': 'application/x-ndjson' };
const multiRequest = {
  method: 'POST',
  path: '/_msearch?rest_total_hits_as_int=true',
  headers: ndjsonHeaders,
  body: ndjson([
    { index: 'index_*' }, matchFoo,
    { index: 'index_2' }, matchAll,
    { index: 'index_1' }, matchFoo,
    { index: 'index_3' }, matchAll,
    {}, matchAll,
  ]),
};
const missingIndexReason = /no.such.index/;
const multiExpected = [
  { total: 2 },
  { total: 1 },
  { total: 1 },
  { error: { type: 'index_not_found_exception', reason: String(missingIndexReason), index: 'index_3' } },
  { total: 4 },
];

function fixtureRows(name, docs, sampleTime) {
  return docs.map(({ index, id, ...record }) => ({
    fixture: name,
    fixture_id: `${index}/${id}`,
    _time: sampleTime,
    ...record,
  }));
}

async function readTenant(base, path, headers, keys) {
  const response = await rawRequest(base, path, { headers });
  assert.ok(response.ok, `GET ${path}: HTTP ${response.status} ${response.text}`);
  return response.text.trim().split('\n').filter(Boolean).map((line) => {
    const row = JSON.parse(line);
    return Object.fromEntries(keys.filter((key) => Object.hasOwn(row, key)).map((key) => [key, row[key]]));
  }).sort((a, b) => String(a.fixture_id).localeCompare(String(b.fixture_id)));
}

async function seedTenant(base, account, project, rows, query) {
  const headers = { AccountID: String(account), ProjectID: String(project) };
  const params = new URLSearchParams({ query, limit: String(rows.length + 1) });
  const path = '/select/logsql/query?' + params;
  const keys = [...new Set(['fixture_id', ...rows.flatMap(Object.keys)])];
  const expected = rows.map((row) => Object.fromEntries(
    Object.entries(row).map(([key, value]) => [key, String(value)]),
  )).sort((a, b) => a.fixture_id.localeCompare(b.fixture_id));
  const label = `VictoriaLogs tenant ${account}:${project}`;
  const existing = await readTenant(base, path, headers, keys);
  if (existing.length || !rows.length) {
    assert.deepEqual(existing, expected, label);
    return;
  }
  const response = await rawRequest(base, '/insert/jsonline?_stream_fields=fixture', {
    method: 'POST',
    headers: { ...headers, ...ndjsonHeaders },
    body: ndjson(rows),
  });
  assert.ok(response.ok, `POST /insert/jsonline: HTTP ${response.status} ${response.text}`);
  await waitUntil(label, 20_000, async () => {
    assert.deepEqual(await readTenant(base, path, headers, keys), expected);
  });
}

async function seedMultiBaseline(base) {
  const { indices, aliases, data_streams } = await request(base, '/_resolve/index/*?expand_wildcards=open');
  const extras = [...indices, ...aliases, ...data_streams].map(({ name }) => name)
    .filter((name) => name !== 'index_1' && name !== 'index_2');
  assert.deepEqual(extras, [], 'P0-ES-MULTI must run in a fresh case-only project');
  for (const { index, id, foo } of multiDocs) {
    await request(base, `/${index}/_doc/${id}`, { method: 'PUT', body: { foo } });
  }
  await request(base, '/_refresh', { method: 'POST' });
  const { hits } = await request(base, '/_search?size=5&track_total_hits=true');
  const observed = hits.hits.map(({ _index, _id, _source }) => ({ index: _index, id: _id, ..._source }))
    .sort((a, b) => a.index.localeCompare(b.index) || a.id.localeCompare(b.id));
  assert.deepEqual(observed, multiDocs, 'Original msearch fixture');
}

async function seedMultiCandidate(base) {
  const rows = fixtureRows('compat-es-multi', multiDocs, '2026-01-02T00:00:00Z');
  for (const [index, project] of Object.entries(multiTenants)) {
    const selected = index === 'index_*' ? rows : rows.filter((row) => row.fixture_id.startsWith(`${index}/`));
    await seedTenant(base, 31, project, selected, '*');
  }
  await seedTenant(base, 0, 0, rows, '*');
}

function multiObservation(payload) {
  return payload.responses?.map((entry) => {
    const cause = entry.error?.root_cause?.[0];
    const reason = cause?.reason ?? null;
    return {
      ...(entry.hits && { total: entry.hits.total ?? null }),
      ...(entry.error && { error: {
        type: cause?.type ?? entry.error.type ?? null,
        reason: missingIndexReason.test(reason) ? String(missingIndexReason) : reason,
        index: cause?.index ?? null,
      } }),
    };
  }) ?? payload;
}

export function multiSearch({ elasticsearch, adapter, victorialogs }) {
  const observe = async (base) => multiObservation(await request(base, multiRequest.path, multiRequest));
  return compareREST({
    setupBaseline: () => seedMultiBaseline(elasticsearch),
    setupCandidate: () => seedMultiCandidate(victorialogs),
    runBaseline: () => observe(elasticsearch),
    runCandidate: () => observe(adapter),
    expectations: multiExpected,
    requests: [multiRequest],
  });
}

function type(name, options) {
  return { type: name, ...options };
}

const commonFields = {
  text: type('text'),
  keyword: type('keyword'),
  number: type('double'),
  geo: type('geo_point'),
};

function level1(kind) {
  return type(kind, {
    properties: {
      level2: type('object', { properties: { leaf1: type('text', { index: false }) } }),
    },
  });
}

const fieldMappings = {
  test1: {
    ...commonFields,
    misc: type('text'),
    object: type('object', { properties: {
      nested1: type('text', { index: false }),
      nested2: type('float', { doc_values: false }),
    } }),
    level1: level1('nested'),
  },
  test2: {
    ...commonFields,
    date: type('date'),
    object: type('object', { properties: {
      nested1: type('text', { index: true }),
      nested2: type('float', { doc_values: true }),
    } }),
    level1: level1('nested'),
  },
  test3: {
    ...commonFields,
    number: type('long'),
    date: type('date'),
    non_indexed_date: type('date', { index: false }),
    non_indexed_keyword: type('keyword', { index: false }),
    non_indexed_boolean: type('boolean', { index: false }),
    non_indexed_ip: type('ip', { index: false }),
    non_indexed_geo_point: type('geo_point', { index: false }),
    geo: type('keyword'),
    object: type('nested', { properties: {
      nested1: type('long', { index: false }),
      nested2: type('keyword', { doc_values: false }),
    } }),
    level1: level1('object'),
  },
};

const fieldPath = '/test1,test2,test3/_field_caps';
const fieldRequests = [
  { method: 'GET', path: fieldPath + '?fields=text,keyword,number,date,geo' },
  { method: 'POST', path: fieldPath, body: { fields: ['text'] }, requires: 'gte_v8.5.0' },
];
const isFalse = Symbol('YAML is_false');

function capabilityExpectations(path, aggregatable, indices, absentPaths = path, aggIndices = 'non_aggregatable_indices') {
  return [
    [`fields.${path}.searchable`, true],
    [`fields.${path}.aggregatable`, aggregatable],
    [`fields.${absentPaths}.indices`, indices],
    [`fields.${absentPaths}.non_searchable_indices`, isFalse],
    [`fields.${absentPaths}.${aggIndices}`, isFalse],
  ];
}

const fieldAssertions = [
  [
    ...capabilityExpectations('text.text', false, isFalse),
    ...capabilityExpectations('keyword.keyword', true, isFalse, 'text.keyword'),
    ...capabilityExpectations('number.double', true, ['test1', 'test2']),
    ...capabilityExpectations('number.long', true, ['test3']),
    ...capabilityExpectations('date.date', true, isFalse),
    ...capabilityExpectations('geo.geo_point', true, ['test1', 'test2']),
    ...capabilityExpectations('geo.keyword', true, ['test3'], 'geo.keyword', 'on_aggregatable_indices'),
  ],
  [
    ['fields.text.text.searchable', true],
    ['fields.text.text.aggregatable', false],
    ['fields.keyword', isFalse],
  ],
];

function fieldObservation(payload, assertions) {
  return Object.fromEntries(assertions.map(([path, expected]) => {
    const actual = path.split('.').reduce((value, part) => value?.[part], payload);
    // The YAML runner considers missing, null, false, empty text and zero false.
    const falseValue = actual == null || /^(?:false|0)?$/i.test(String(actual));
    return [path, expected === isFalse && falseValue ? false : actual ?? null];
  }));
}

async function seedFieldsBaseline(base) {
  for (const [index, properties] of Object.entries(fieldMappings)) {
    const path = `/${index}`;
    const exists = await rawRequest(base, path, { method: 'HEAD' });
    if (exists.status === 404) {
      await request(base, path, { method: 'PUT', body: { mappings: { properties } } });
    } else {
      assert.ok(exists.ok, `HEAD ${path}: HTTP ${exists.status}`);
    }
  }
}

async function seedFieldsCandidate(base) {
  const name = 'compat-es-fields';
  const sample = { id: '1', text: 'sample text', keyword: 'sample', geo: '42,-71' };
  const date = '2026-01-02T00:00:00Z';
  const rows = fixtureRows(name, [
    { index: 'test1', ...sample, number: 1.25, misc: 'sample' },
    { index: 'test2', ...sample, number: 2.5, date },
    { index: 'test3', ...sample, number: 3, geo: 'unknown', date },
  ], date);
  const query = `fixture:"${name}"`;
  for (const [i, row] of rows.entries()) {
    await seedTenant(base, 33, i + 1, [row], query);
  }
}

export function fieldCaps({ elasticsearch, adapter, victorialogs }) {
  const observe = (base) => Promise.all(fieldRequests.map(async (query, i) =>
    fieldObservation(await request(base, query.path, query), fieldAssertions[i])));
  const expectations = fieldAssertions.map((assertions) =>
    Object.fromEntries(assertions.map(([path, expected]) => [path, expected === isFalse ? false : expected])));
  return compareREST({
    setupBaseline: () => seedFieldsBaseline(elasticsearch),
    setupCandidate: async () => {
      for (const [index, properties] of Object.entries(fieldMappings)) {
        await defineLogMappings(adapter, { index, baseFieldTypes: properties });
      }
      await seedFieldsCandidate(victorialogs);
    },
    runBaseline: () => observe(elasticsearch),
    runCandidate: () => observe(adapter),
    expectations,
    requests: fieldRequests,
  });
}
