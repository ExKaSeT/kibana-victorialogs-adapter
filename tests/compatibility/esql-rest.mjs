import assert from 'node:assert/strict';
import { rawRequest, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { compareREST } from './rest-case.mjs';

export const esqlFilterSource = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  file: 'x-pack/plugin/esql/qa/server/src/main/java/org/elasticsearch/xpack/esql/qa/rest/RestEsqlTestCase.java',
  name: 'testTopLevelFilterBoolMerged', variant: 'ported',
  note: 'Preserves the 1000 records, three Elasticsearch shards, 100 requests and exact long result. Adds fixture isolation and an aliased control for the same filter composition.',
};

const index = 'compat-esql-merged';
const fixture = {
  index, tag: index,
  events: Array.from({ length: 1000 }, (_, value) => ({
    '@timestamp': '2020-12-12', test: `value${value}`, value, event_id: `esql-${value}`, fixture: index,
  })),
};

async function seedReference(elasticsearch) {
  const lookup = await rawRequest(elasticsearch, `/${index}`, { method: 'HEAD' });
  if (lookup.status === 404) {
    await request(elasticsearch, `/${index}`, { method: 'PUT', body: {
      settings: { number_of_shards: 3 },
      mappings: { properties: { fixture: { type: 'keyword' }, event_id: { type: 'keyword' } } },
    } });
  } else {
    assert.ok(lookup.ok, `fixture lookup HTTP ${lookup.status}`);
  }
  await seedElasticsearch(elasticsearch, fixture);
  const response = await request(elasticsearch, `/${index}/_count`);
  assert.equal(response.count, fixture.events.length);
}

async function seedCandidate(victorialogs) {
  const events = fixture.events.map((event) => ({ ...event, '@timestamp': '2020-12-12T00:00:00.000Z' }));
  await seedVictoriaLogs(victorialogs, { ...fixture, events });
  const query = new URLSearchParams({ query: `fixture:"${index}"`, limit: String(events.length + 1) });
  await waitUntil('ES|QL VictoriaLogs fixture', 20_000, async () => {
    const response = await rawRequest(victorialogs, `/select/logsql/query?${query}`);
    assert.ok(response.ok, response.text);
    const rows = response.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
    assert.deepEqual(rows.map(({ test, value }) => [test, Number(value)]).sort(),
      events.map(({ test, value }) => [test, value]).sort());
  });
}

export function esqlFilter({ elasticsearch, adapter, victorialogs }) {
  const body = {
    query: `FROM ${index} | WHERE @timestamp > "2010-01-01" | STATS SUM(value)`,
    filter: { bool: { filter: [
      { range: { '@timestamp': { gte: '2020-12-12' } } }, { match: { test: 'value12' } }, { term: { fixture: index } },
    ] } },
  };
  const path = '/_query';
  const method = 'POST';
  const repeat = 100;
  const expected = { status: 200, columns: [{ name: 'SUM(value)', type: 'long' }], values: [[12]] };
  const aliased = { ...body, query: body.query.replace('STATS SUM(value)', 'STATS total = SUM(value)') };
  async function observe(base, requestBody) {
    const result = await rawRequest(base, path, { method, body: requestBody });
    if (!result.ok) return { status: result.status, error: result.text };
    const { columns, values } = JSON.parse(result.text);
    return { status: result.status, columns, values };
  }
  async function run(base) {
    const original = [];
    for (let i = 0; i < repeat; i++) {
      const result = await observe(base, body);
      original.push(result);
      if (result.status !== 200) break;
    }
    return { original, aliased: await observe(base, aliased) };
  }
  return compareREST({
    setupBaseline: () => seedReference(elasticsearch), setupCandidate: () => seedCandidate(victorialogs),
    runBaseline: () => run(elasticsearch), runCandidate: () => run(adapter),
    expectations: {
      original: Array.from({ length: repeat }, () => expected),
      aliased: { ...expected, columns: [{ name: 'total', type: 'long' }] },
    },
    requests: [{ method, path, body, repeat }, { method, path, body: aliased }],
  });
}
