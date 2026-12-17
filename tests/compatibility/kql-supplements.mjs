import assert from 'node:assert/strict';
import { discover } from './discover.mjs';
import { setDiscoverSettings } from './discover-grid.mjs';
import { defineLogMappings, prepareMappedUI, rawRequest, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';

const kibana = '3544eac4694b201b2dfb2ece54b8d28c08389679';
const elasticsearch = '104cb8651ae63460f8147c582dcdbf5c38451712';
const kqlTests = 'src/platform/packages/shared/kbn-es-query/src/kuery';
const baseFieldTypes = { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' };
const searchOptions = { timeout: 10_000, requireCompletedSearch: true };

function dataset(tag, day, types, rows) {
  const date = (seconds) => `2026-02-${day}T00:00:${seconds}.000Z`;
  return {
    index: tag, dataViewID: tag, tag, start: date('00'), end: date('59'),
    baseFieldTypes, extraFieldTypes: types,
    events: rows.map(([event_id, fields], index) => ({
      event_id, fixture: tag, '@timestamp': date(String(index + 1).padStart(2, '0')), ...fields,
    })),
  };
}

function kibanaSource(file, note, related = []) {
  return {
    sha: kibana, file, variant: 'ported', note,
    url: `https://github.com/elastic/kibana/blob/${kibana}/${file}`,
    related,
  };
}

const wildcardField = 'machine.os.keyword';
const wildcardDataset = dataset('compat-kql-wildcards', '11', {
  [wildcardField]: 'keyword', extension: 'text', ext_other: 'text',
}, [
  ['literal-star', { [wildcardField]: 'win*', extension: 'jpg' }],
  ['wildcard-match', { [wildcardField]: 'windows', ext_other: 'jpg' }],
  ['uppercase', { [wildcardField]: 'WINDOWS', extension: 'png' }],
  ['backslash', { [wildcardField]: String.raw`c:\kibana`, extension: 'png' }],
  ['quote', { [wildcardField]: 'I said, "Hello."', extension: 'png' }],
  ['keywords', { [wildcardField]: 'foo and bar or baz not qux', extension: 'png' }],
]);

const term = (field, value) => ['term', field, value];
const literalQuery = (kql, id, value) => ({ kql, ids: [id], clauses: [term(wildcardField, value)] });
const wildcardQueries = [
  { kql: `${wildcardField}: win*`, ids: ['wildcard-match', 'literal-star'], clauses: [['wildcard', wildcardField, 'win*']] },
  literalQuery(String.raw`machine.os.keyword: win\*`, 'literal-star', 'win*'),
  literalQuery('machine.os.keyword: "win*"', 'literal-star', 'win*'),
  literalQuery(String.raw`machine.os.keyword: "I said, \"Hello.\""`, 'quote', 'I said, "Hello."'),
  literalQuery('machine.os.keyword: "foo and bar or baz not qux"', 'keywords', 'foo and bar or baz not qux'),
  {
    kql: String.raw`machine.os.keyword: foo \and bar \or baz \not qux`,
    ids: [],
    clauses: [term(wildcardField, 'foo and bar or baz \not qux')],
  },
  { kql: String.raw`machine.os.keyword: *\\*`, ids: ['backslash'], clauses: [['wildcard', wildcardField, String.raw`*\\*`]] },
  { kql: 'ext*:jpg', ids: ['wildcard-match', 'literal-star'], clauses: [['match', 'extension', 'jpg'], ['match', 'ext_other', 'jpg']] },
];

async function wildcardProfile(options, allowLeadingWildcards, queries) {
  const restore = await setDiscoverSettings(options.context, options.kibana, {
    'query:allowLeadingWildcards': allowLeadingWildcards,
  });
  try {
    return await discover({ ...options, queries, searchOptions });
  } catch (error) {
    return { failure: error.message, observations: error.evidence };
  } finally {
    await restore();
  }
}

export const classicKqlWildcards = {
  requirement: 'Classic KQL distinguishes literal wildcard, backslash, quoted text and reserved words, expands wildcard field names, and rejects a forbidden leading wildcard locally.',
  source: kibanaSource(`${kqlTests}/functions/is.test.ts`,
    'Ports the keyword wildcard, backslash and field name cases. In Classic the escape before interior not produces a newline followed by ot, while quoting all keywords yields a match. Uses isolated documents and explicitly sets query:allowLeadingWildcards per profile.',
    [`https://github.com/elastic/kibana/blob/${kibana}/${kqlTests}/utils/escape_kuery.test.ts`]),
  dataset: wildcardDataset,
  prepare: prepareMappedUI,
  load: async () => async (options) => {
    const allowed = await wildcardProfile(options, true, wildcardQueries);
    const forbidden = await wildcardProfile(options, false, [
      { kql: 'machine.os.keyword: *dows', uiError: /Leading wildcards are disabled/ },
      { kql: 'machine.os.keyword: windows', ids: ['wildcard-match'] },
    ]);
    const evidence = { allowLeadingWildcards: { true: allowed, false: forbidden }, fieldCaps: options.fieldCaps };
    const failures = [allowed.failure, forbidden.failure].filter(Boolean);
    if (failures.length) throw Object.assign(new Error(failures.join('\n')), { evidence });
    return evidence;
  },
};

const presenceDataset = dataset('compat-kql-presence', '12', { 'extension.raw': 'keyword', present: 'keyword' }, [
  ['missing', { 'extension.raw': 'jpg' }],
  ['null', { 'extension.raw': 'jpg', present: null }],
  ['empty', { 'extension.raw': 'css', present: '' }],
  ['nonempty', { 'extension.raw': 'css', present: 'defined' }],
]);

function createView(kibana, { dataViewID, index }) {
  return request(kibana, '/api/data_views/data_view', {
    method: 'POST',
    headers: { 'kbn-xsrf': 'compatibility-test' },
    body: { override: true, data_view: { id: dataViewID, title: index, timeFieldName: '@timestamp' } },
  });
}

async function observeFixture(backend, data, fieldNames, observeRow) {
  const documents = await waitUntil('fixture', 30_000, async () => {
    const response = await request(backend, `/${data.index}/_search`, {
      method: 'POST', body: { size: data.events.length + 1, query: { term: { fixture: data.tag } } },
    });
    const sources = response.hits.hits.map(({ _source }) => _source);
    assert.deepEqual(sources.map(({ event_id }) => event_id).sort(), data.events.map(({ event_id }) => event_id).sort());
    return sources.map(observeRow);
  });
  const fieldCaps = await waitUntil('fixture field capabilities', 70_000, async () => {
    const { fields } = await request(backend, `/${data.index}/_field_caps?fields=${fieldNames.join(',')}`);
    for (const field of fieldNames) assert.ok(fields[field], `missing field capability ${field}`);
    return fields;
  });
  return { documents, fieldCaps };
}

async function preparePresence(backend, kibana, victorialogs, data) {
  if (victorialogs) {
    await defineLogMappings(backend, data);
    await seedVictoriaLogs(victorialogs, data);
  } else {
    await seedElasticsearch(backend, data);
  }
  const describePresence = (row) => ({
    id: row.event_id, hasField: Object.hasOwn(row, 'present'), value: row.present, extension: row['extension.raw'],
  });
  const observed = await observeFixture(backend, data, Object.keys(data.extraFieldTypes), describePresence);
  const expected = new Map([
    ['missing', undefined], ['null', victorialogs ? undefined : null],
    ['empty', victorialogs ? undefined : ''], ['nonempty', 'defined'],
  ]);
  for (const { id, hasField, value } of observed.documents) {
    assert.equal(hasField, expected.get(id) !== undefined, id);
    assert.equal(value, expected.get(id), id);
  }
  const { aggregations } = await request(backend, `/${data.index}/_search`, {
    method: 'POST',
    body: {
      size: 0, query: { term: { fixture: data.tag } },
      aggs: { absent: { missing: { field: 'present' } } },
    },
  });
  observed.missingCount = aggregations.absent.doc_count;
  assert.equal(observed.missingCount, victorialogs ? 3 : 2);
  if (victorialogs) {
    const params = new URLSearchParams({ query: `fixture:"${data.tag}"` });
    const raw = await rawRequest(victorialogs, `/select/logsql/query?${params}`);
    assert.ok(raw.ok, raw.text);
    const rows = raw.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
    assert.deepEqual(rows.map(({ event_id }) => event_id).sort(), data.events.map(({ event_id }) => event_id).sort());
    observed.victoriaLogsDocuments = rows.map(describePresence);
    for (const row of rows) {
      assert.equal(Object.hasOwn(row, 'present'), expected.get(row.event_id) !== undefined, row.event_id);
      assert.equal(row.present, expected.get(row.event_id), row.event_id);
    }
  }
  await createView(kibana, data);
  return observed;
}

async function observeDiscover(options, queries) {
  try {
    return { ...await discover({ ...options, queries, searchOptions }), setup: options.fieldCaps };
  } catch (error) {
    error.evidence = { ...error.evidence, setup: options.fieldCaps };
    throw error;
  }
}

export const classicKqlPresence = {
  requirement: 'Classic treats empty keywords as absent only on the adapter. Exact empty equality matches no candidate documents. Dotted and unknown fields retain their behavior.',
  source: kibanaSource('src/platform/test/functional/apps/discover/group5/_filter_editor.ts',
    'Uses the upstream extension.raw field in the KQL bar. A four-row supplemental fixture separates omitted, null, empty and nonempty values. Elasticsearch treats null and missing as absent.',
    [`https://github.com/elastic/elasticsearch/blob/${elasticsearch}/x-pack/plugin/kql/src/yamlRestTest/resources/rest-api-spec/test/kql/40_kql_exist_query.yml`]),
  dataset: presenceDataset,
  prepare: preparePresence,
  load: async () => (options) => observeDiscover(options, [
    { kql: 'extension.raw:css', ids: ['nonempty', 'empty'], clauses: [term('extension.raw', 'css')] },
    { kql: 'present:*', ids: options.stand === 'candidate' ? ['nonempty'] : ['nonempty', 'empty'], clauses: [['exists', 'present']] },
    { kql: 'NOT present:*', ids: options.stand === 'candidate' ? ['empty', 'null', 'missing'] : ['null', 'missing'], clauses: [['exists', 'present']] },
    { kql: 'present:""', ids: options.stand === 'candidate' ? [] : ['empty'], clauses: [term('present', '')] },
    { kql: 'NOT present:""', ids: options.stand === 'candidate' ? ['nonempty', 'empty', 'null', 'missing'] : ['nonempty', 'null', 'missing'], clauses: [term('present', '')] },
    { kql: 'absent_field:*', ids: [] },
  ]),
};

const metadataTypes = { active: 'boolean', score: 'long', 'extension.raw': 'keyword' };
const metadataDataset = {
  ...dataset('compat-kql-metadata', '13', metadataTypes, [
    ['numeric-one', { active: false, score: 1, variant: 1, 'extension.raw': 'jpg' }],
    ['numeric-ten', { active: true, score: 10, variant: 10, 'extension.raw': 'css' }],
    ['boolean-low', { active: false, score: 2, variant: false, 'extension.raw': 'css' }],
    ['boolean-high', { active: true, score: 9, variant: true, 'extension.raw': 'png' }],
  ]),
  index: 'compat-kql-metadata-*',
};

async function prepareMetadata(backend, kibana, victorialogs, data) {
  for (const [kind, events] of [['long', data.events.slice(0, 2)], ['boolean', data.events.slice(2)]]) {
    const source = {
      ...data, index: `${data.tag}-${kind}`, events, extraFieldTypes: { ...metadataTypes, variant: kind },
    };
    if (victorialogs) {
      await defineLogMappings(backend, source);
    } else {
      await seedElasticsearch(backend, source);
    }
  }
  if (victorialogs) await seedVictoriaLogs(victorialogs, data);
  const observed = await observeFixture(backend, data, [...Object.keys(data.extraFieldTypes), 'variant'], (row) => ({
    id: row.event_id, active: row.active, score: row.score, variant: row.variant, extension: row['extension.raw'],
  }));
  await createView(kibana, data);
  return observed;
}

const metadataQueries = [
  { kql: 'active:false', ids: ['boolean-low', 'numeric-one'], clauses: [['match', 'active', false]] },
  { kql: 'score > 2', ids: ['boolean-high', 'numeric-ten'] },
  { kql: 'extension.raw:css', ids: ['boolean-low', 'numeric-ten'], clauses: [term('extension.raw', 'css')] },
  { kql: 'variant:*', ids: ['boolean-high', 'boolean-low', 'numeric-ten', 'numeric-one'] },
  {
    kql: 'active:true AND (score > 2 OR extension.raw:jpg)',
    ids: ['boolean-high', 'numeric-ten'], clauses: [['bool', 'minimum_should_match', 1, 2]],
  },
  {
    kql: 'active:false AND (score > 2 OR extension.raw:png)',
    ids: [], clauses: [['bool', 'minimum_should_match', 1, 2]],
  },
  { kql: 'this is > not valid', uiError: /Expected .+ but/i },
  { kql: 'score:nope', backendError: /(?:query_shard_exception|number_format_exception|illegal_argument_exception).*nope/i },
  { kql: '', ids: ['boolean-high', 'boolean-low', 'numeric-ten', 'numeric-one'] },
];

async function verifyMetadata(options) {
  const evidence = { setup: options.fieldCaps, failures: [] };
  try {
    evidence.results = await observeDiscover(options, metadataQueries);
  } catch (error) {
    evidence.results = error.evidence;
    evidence.failures.push(error.message);
  }
  const expected = { active: ['boolean'], score: ['long'], 'extension.raw': ['keyword'], variant: ['boolean', 'long'] };
  evidence.types = Object.fromEntries(Object.keys(expected)
    .map((field) => [field, Object.keys(options.fieldCaps.fieldCaps[field]).sort()]));
  try {
    assert.deepEqual(evidence.types, expected, 'KQL field capabilities for both source indices');
  } catch (error) {
    evidence.failures.push(error.message);
  }
  if (evidence.failures.length) throw Object.assign(new Error(evidence.failures.join('\n')), { evidence });
  return evidence;
}

export const classicKqlMetadata = {
  requirement: 'Classic uses numeric, Boolean, dotted and mixed mappings and distinguishes KQL syntax rejection from backend execution failure.',
  source: kibanaSource('src/platform/test/functional/apps/discover/group1/_discover_histogram.ts',
    'Preserves the malformed upstream expression and clears the query after the error. Uses explicit mixed mappings to distinguish KQL syntax failures from backend numeric conversion failures.',
    [`https://github.com/elastic/kibana/blob/${kibana}/${kqlTests}/functions/is.test.ts`,
      `https://github.com/elastic/elasticsearch/blob/${elasticsearch}/rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/field_caps/10_basic.yml`]),
  dataset: metadataDataset,
  prepare: prepareMetadata,
  load: async () => verifyMetadata,
};
