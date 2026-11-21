import assert from 'node:assert/strict';
import { setTimeout as delay } from 'node:timers/promises';
import { discover } from './discover.mjs';
import { ndjson, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';

const sha = '104cb8651ae63460f8147c582dcdbf5c38451712';
const file = 'x-pack/plugin/kql/src/yamlRestTest/resources/rest-api-spec/test/kql/50_kql_nested_fields_query.yml';
const index = 'compat-kql-nested';
const timestamp = (seconds) => `2026-02-14T00:00:0${seconds}.000Z`;
const events = [
  { event_id: 'doc-1', '@timestamp': timestamp(1), fixture: index, courses: [
    { name: 'Object Oriented Programming', credits: 3 },
    { name: 'Theory of Computation', credits: 4 },
  ] },
  { event_id: 'doc-42', '@timestamp': timestamp(2), fixture: index, courses: [
    { name: 'Precalculus', credits: 1 },
    { name: 'Linear Algebra', credits: 3 },
  ] },
];
const experiment = {
  index, tag: index, dataViewID: index, events, start: timestamp(0), end: timestamp(9),
};
const positive = 'courses: { name: object oriented programming AND credits >= 3 }';
const negative = 'courses: { name: object oriented programming AND credits > 3 }';

async function prepareNested(backend, kibana, victorialogs) {
  if (victorialogs) {
    // Keep distinguishable rows in the candidate even though it has no nested mapping.
    await seedVictoriaLogs(victorialogs, experiment);
    await waitUntil('nested control fixture', 30_000, async () => {
      const response = await request(backend, `/${index}/_search`, {
        method: 'POST', body: { query: { term: { fixture: index } } },
      });
      assert.deepEqual(response.hits.hits.map(({ _source }) => _source.event_id).sort(), ['doc-1', 'doc-42']);
    });
    return { backend, candidate: true };
  }
  const response = await fetch(`${backend}/${index}`, { method: 'HEAD', signal: AbortSignal.timeout(10_000) });
  if (response.status === 404) {
    await request(backend, `/${index}`, {
      method: 'PUT',
      body: { mappings: { properties: {
        '@timestamp': { type: 'date' }, event_id: { type: 'keyword' }, fixture: { type: 'keyword' },
        courses: { type: 'nested', properties: { name: { type: 'text' }, credits: { type: 'integer' } } },
      } } },
    });
  } else {
    assert.ok(response.ok, `nested fixture index: HTTP ${response.status}`);
  }
  await seedElasticsearch(backend, experiment);
  await request(kibana, '/api/data_views/data_view', {
    method: 'POST',
    headers: { 'kbn-xsrf': 'compatibility-test' },
    body: { override: true, data_view: { id: index, title: index, timeFieldName: '@timestamp' } },
  });
  return { backend };
}

async function referenceNested(options) {
  return discover({
    ...options,
    queries: [
      { kql: positive, ids: ['doc-1'], clauses: [['nested', 'courses']], documentIDs: ['doc-1'] },
      { kql: negative, ids: [], clauses: [['nested', 'courses']] },
    ],
    searchOptions: { timeout: 10_000, requireCompletedSearch: true },
  });
}

async function refuseNested(backend, capture) {
  const result = await Promise.race([capture, delay(90_000, null, { ref: false })]);
  assert.ok(result, 'No reference KQL request was captured');
  assert.ifError(result.referenceError);
  const { dsl } = result.checks[0];
  assert.equal(dsl.length, 1, 'reference Discover document query count');
  const path = '/_msearch';
  const body = ndjson([
    { index }, { query: dsl[0] },
    { index }, { query: { term: { fixture: index } } },
  ]);
  const response = await request(backend, path, { method: 'POST', body, headers: { 'content-type': 'application/x-ndjson' } });
  const evidence = { path, body, response };
  try {
    assert.equal(response.responses.length, 2);
    assert.equal(response.responses[0].status, 400);
    assert.equal(response.responses[0].error?.type, 'unsupported_feature');
    assert.match(response.responses[0].error?.reason ?? '', /unsupported query: nested\b/);
    assert.equal(response.responses[1].hits.total.value, 2, 'control item in the same batch');
    assert.deepEqual(response.responses[1].hits.hits.map(({ _source }) => _source.event_id).sort(), ['doc-1', 'doc-42']);
  } catch (error) {
    error.evidence = evidence;
    throw error;
  }
  return evidence;
}

export const classicKqlNested = {
  requirement: 'Reference Kibana preserves same-child matching for nested KQL. The candidate explicitly rejects its actual nested DSL in the corresponding msearch item.',
  source: {
    sha, file, variant: 'ported', url: `https://github.com/elastic/elasticsearch/blob/${sha}/${file}`,
    note: 'Preserves the two named course fixtures and the opposing credit bounds from Field scoping syntax. Omitted unrelated staff, department and session fields. The candidate asserts the typed unsupported contract using the live reference document query.',
  },
  dataset: experiment,
  prepare: prepareNested,
  load: async () => {
    let publish;
    const reference = new Promise((resolve) => { publish = resolve; });
    return async (options) => {
      const { fieldCaps } = options;
      if (fieldCaps.candidate) return refuseNested(fieldCaps.backend, reference);
      try {
        const result = await referenceNested(options);
        publish(result);
        return result;
      } catch (referenceError) {
        publish({ referenceError });
        throw referenceError;
      }
    };
  },
};
