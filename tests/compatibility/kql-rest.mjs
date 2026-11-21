import assert from 'node:assert/strict';
import { ndjson, rawRequest, request } from './fixture.mjs';
import { upstreamKql } from './kql-corpus.mjs';

const directory = 'x-pack/plugin/kql/src/yamlRestTest/resources/rest-api-spec/test/kql';
export const kqlRESTSource = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  file: directory,
  url: `https://github.com/elastic/elasticsearch/tree/104cb8651ae63460f8147c582dcdbf5c38451712/${directory}`,
  variant: 'ported',
  note: 'HTTP port of the four Elasticsearch KQL YAML suites. It retains mappings, documents, request options and upstream assertions. Only index names are prefixed for isolation.',
};

async function seed(elasticsearch, index, suite) {
  const lookup = await rawRequest(elasticsearch, index, { method: 'HEAD' });
  if (lookup.status === 404) {
    const properties = Object.fromEntries(Object.entries(suite.mappings).map(([field, type]) => [field, { type }]));
    await request(elasticsearch, index, { method: 'PUT', body: { mappings: { properties } } });
  } else {
    assert.ok(lookup.ok, `HEAD ${index} returned ${lookup.status}`);
  }
  const bulk = await request(elasticsearch, `${index}/_bulk?refresh=true`, {
    method: 'POST',
    headers: { 'content-type': 'application/x-ndjson' },
    body: ndjson(suite.documents.flatMap(([id, source]) => [{ index: { _id: id } }, source])),
  });
  assert.equal(bulk.errors, false, JSON.stringify(bulk.items));
}

async function check(elasticsearch, index, kql, assertions, contains = []) {
  const status = assertions['error.type'] ? 400 : 200;
  const path = `${index}/_search?rest_total_hits_as_int=true${status === 400 ? '&error_trace=true' : ''}`;
  const body = { query: { kql } };
  const result = await rawRequest(elasticsearch, path, { method: 'POST', body });
  const payload = JSON.parse(result.text);
  const actual = Object.fromEntries(Object.keys(assertions).map((key) => {
    const value = key.split('.').reduce((part, segment) => part?.[segment], payload);
    return [key, contains.includes(key) ? value?.includes(assertions[key]) : value];
  }));
  const expected = Object.fromEntries(Object.entries(assertions).map(([key, value]) => [key, contains.includes(key) ? true : value]));
  const ids = payload.hits?.hits?.map(({ _id }) => _id);
  return { path, body, expected: { status, assertions, contains }, actual: { status: result.status, assertions: actual, ids },
    passed: result.status === status && Object.entries(expected).every(([key, value]) => actual[key] === value) };
}

export async function kqlREST({ elasticsearch }) {
  const observations = [];
  try {
    for (const suite of upstreamKql) {
      const index = `/compat-native-kql-${suite.file.slice(0, 2)}`;
      await seed(elasticsearch, index, suite);
      for (const { name, checks } of suite.cases) {
        const steps = await Promise.all(checks.map((args) => check(elasticsearch, index, ...args)));
        observations.push({ file: `${directory}/${suite.file}`, name, steps });
      }
    }
    const failures = observations.flatMap(({ name, steps }) => steps.filter(({ passed }) => !passed)
      .map(({ body, actual }) => `${name}: ${JSON.stringify(body.query.kql)} → HTTP ${actual.status}`));
    assert.deepEqual(failures, []);
    return observations;
  } catch (error) {
    error.details = { observations };
    throw error;
  }
}
