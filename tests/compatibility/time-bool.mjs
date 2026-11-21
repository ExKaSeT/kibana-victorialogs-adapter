import assert from 'node:assert/strict';
import { ndjson, rawRequest, request, waitUntil } from './fixture.mjs';
import { compareREST } from './rest-case.mjs';

const sha = '104cb8651ae63460f8147c582dcdbf5c38451712';

export const timeFiltersSource = {
  sha,
  file: 'modules/aggregations/src/yamlRestTest/resources/rest-api-spec/test/aggregations/date_histogram.yml',
  name: 'Date histogram with contradicting filters',
  variant: 'ported',
  note: 'HTTP port of the YAML case. Both sides declare dt as date. The VictoriaLogs fixture adds a separate ingestion timestamp.',
};

export const boolQuerySource = {
  sha,
  file: 'server/src/internalClusterTest/java/org/elasticsearch/search/query/SearchQueryIT.java',
  name: 'testBoolQueryMinShouldMatchBiggerThanNumberOfShouldClauses',
  variant: 'ported',
  note: 'HTTP port with a dedicated index and tenant. Send the original document IDs and array to VictoriaLogs, which stores the array as a JSON string. Compare the original hit count and raw _id assertions.',
};

const timeSpec = {
  index: 'test_date_filter',
  project: '1',
  mappings: { properties: { dt: { type: 'date' } } },
  documents: [
    { id: '1', source: { dt: '2002-09-26' } },
    { id: '2', source: { dt: '2005-02-02' } },
    { id: '3', source: { dt: '2004-02-02' } },
  ],
};

const boolSpec = {
  index: 'test_bool_msm',
  project: '2',
  documents: [
    { id: '1', source: { field1: ['value1', 'value2', 'value3'] } },
    { id: '2', source: { field2: 'value1' } },
  ],
};

async function seedElasticsearch(elasticsearch, { index, mappings, documents }) {
  const root = `/${index}`;
  const lookup = await rawRequest(elasticsearch, root, { method: 'HEAD' });
  if (lookup.status === 404) {
    await request(elasticsearch, root, { method: 'PUT', body: { mappings } });
  } else {
    assert.ok(lookup.ok, `HEAD ${root} returned HTTP ${lookup.status}`);
  }

  const bulk = await request(elasticsearch, `${root}/_bulk?refresh=true`, {
    method: 'POST',
    body: ndjson(documents.flatMap(({ id, source }) => [{ index: { _id: id } }, source])),
    headers: { 'content-type': 'application/x-ndjson' },
  });
  assert.equal(bulk.errors, false, JSON.stringify(bulk.items));
  const source = await request(elasticsearch, `${root}/_search`, {
    method: 'POST',
    body: { size: documents.length + 1 },
  });
  assert.deepEqual(source.hits.hits
    .map((hit) => ({ id: hit._id, source: hit._source }))
    .sort((left, right) => left.id.localeCompare(right.id)), documents);
  if (mappings) {
    const indexMapping = await request(elasticsearch, `${root}/_mapping`);
    assert.deepEqual(indexMapping[index].mappings, mappings);
  }
}

async function seedVictoriaLogs(victorialogs, { project, documents }) {
  const headers = { AccountID: '32', ProjectID: project };
  const path = `/select/logsql/query?query=*&limit=${documents.length + 1}`;
  const values = (source) => Object.fromEntries(Object.entries(source)
    .map(([field, value]) => [field, Array.isArray(value) ? JSON.stringify(value) : value]));
  const expected = documents.map(({ id, source }) => ({ id, source: values(source) }));
  const fields = [...new Set(documents.flatMap(({ source }) => Object.keys(source)))];

  async function observe() {
    const result = await rawRequest(victorialogs, path, { headers });
    assert.ok(result.ok, `GET ${path} returned HTTP ${result.status}: ${result.text}`);
    return result.text.trim().split('\n').filter(Boolean).map((line) => {
      const event = JSON.parse(line);
      return {
        id: event._id,
        source: Object.fromEntries(fields.filter((field) => Object.hasOwn(event, field))
          .map((field) => [field, event[field]])),
      };
    }).sort((left, right) => left.id.localeCompare(right.id));
  }

  const existing = await observe();
  if (existing.length) {
    assert.deepEqual(existing, expected);
    return;
  }

  const events = documents.map(({ id, source }, index) => ({
    _time: `2026-01-01T00:00:0${index + 1}Z`,
    _id: id,
    ...source,
  }));
  const result = await rawRequest(victorialogs, '/insert/jsonline', {
    method: 'POST',
    body: ndjson(events),
    headers: { ...headers, 'content-type': 'application/x-ndjson' },
  });
  assert.ok(result.ok, `VictoriaLogs ingest returned HTTP ${result.status}: ${result.text}`);
  await waitUntil('VictoriaLogs fixture', 20_000, async () => assert.deepEqual(await observe(), expected));
}

async function observeSearch(base, { method, path, body }, checkId) {
  const result = await rawRequest(base, path, { method, body });
  if (!result.ok) {
    return { status: result.status, error: result.text };
  }
  let payload;
  try {
    payload = JSON.parse(result.text);
  } catch {
    return { status: result.status, malformedJSON: result.text };
  }
  return {
    status: result.status,
    total: payload.hits?.total?.value ?? null,
    ...(checkId && { firstId: payload.hits?.hits?.[0]?._id ?? null }),
  };
}

function compareSearch({ elasticsearch, adapter, victorialogs }, spec, bodies, expectations) {
  const requests = bodies.map((body) => ({ method: 'POST', path: `/${spec.index}/_search`, body }));
  const observe = (base) => Promise.all(requests.map((search, index) =>
    observeSearch(base, search, Object.hasOwn(expectations[index], 'firstId'))
      .catch((error) => ({ error: error.message }))));
  return compareREST({
    setupBaseline: () => seedElasticsearch(elasticsearch, spec),
    setupCandidate: async () => {
      if (spec.mappings) {
        await request(adapter, `/${spec.index}`, { method: 'PUT', body: { mappings: spec.mappings } });
        const observed = await request(adapter, `/${spec.index}/_mapping`);
        assert.deepEqual(observed[spec.index].mappings, spec.mappings);
      }
      await seedVictoriaLogs(victorialogs, spec);
    },
    runBaseline: () => observe(elasticsearch),
    runCandidate: () => observe(adapter),
    requests,
    expectations,
  });
}

export function timeFilters(stands) {
  const body = {
    query: {
      bool: {
        must: [
          { range: { dt: { lte: '2002-09-26||/d' } } },
          { range: { dt: { gte: '2005||/y' } } },
        ],
      },
    },
    aggs: { histo: { date_histogram: { field: 'range', calendar_interval: 'year' } } },
  };
  return compareSearch(stands, timeSpec, [body], [{ status: 200, total: 0 }]);
}

export function boolQuery(stands) {
  const term = (value) => ({ term: { field1: value } });
  const nested = (minimum) => ({
    bool: { should: [term('value1'), term('value2')], minimum_should_match: minimum },
  });
  const bodies = [
    { must: [term('value1')], should: [nested(3)] },
    { must: [term('value1')], should: [nested(1)], minimum_should_match: 2 },
    { should: [term('value1'), nested(3)], minimum_should_match: 1 },
    { must: [term('value1'), nested(3)] },
  ].map((bool) => ({ query: { bool } }));
  const hit = { status: 200, total: 1, firstId: '1' };
  const empty = { status: 200, total: 0 };
  return compareSearch(stands, boolSpec, bodies, [hit, empty, hit, empty]);
}
