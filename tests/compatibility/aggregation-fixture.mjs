import assert from 'node:assert/strict';
import { defineLogMappings, rawRequest, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { compareREST } from './rest-case.mjs';

const sha = '104cb8651ae63460f8147c582dcdbf5c38451712';
const yamlPath = 'modules/aggregations/src/yamlRestTest/resources/rest-api-spec/test/aggregations';

export function yamlSource(file, name, note) {
  return { sha, file: `${yamlPath}/${file}.yml`, name, variant: 'ported', note };
}

export function javaSource(file, name, note) {
  return { sha, file: `server/src/internalClusterTest/java/org/elasticsearch/search/aggregations/bucket/${file}.java`, name, variant: 'ported', note };
}

const compareIDs = (left, right) => left.event_id.localeCompare(right.event_id);

async function verifyReference(elasticsearch, index, events) {
  const result = await request(elasticsearch, `/${index}/_search`, {
    method: 'POST',
    body: { size: events.length + 1, query: { term: { fixture: events[0].fixture } } },
  });
  assert.equal(result.hits.total.value, events.length);
  assert.deepEqual(result.hits.hits.map(({ _source }) => _source).sort(compareIDs), events.toSorted(compareIDs));
}

async function verifyCandidate(victorialogs, tag, events) {
  const parameters = new URLSearchParams({ query: `fixture:"${tag}"`, limit: String(events.length + 1) });
  const expected = events.map(({ '@timestamp': timestamp, ...fields }) => ({
    ...Object.fromEntries(Object.entries(fields)
      .map(([name, value]) => [name, typeof value === 'object' ? JSON.stringify(value) : String(value)])),
    _time: new Date(timestamp).toISOString(),
  })).sort(compareIDs);
  const fieldNames = new Set(expected.flatMap(Object.keys));
  await waitUntil(`VictoriaLogs aggregation fixture ${tag}`, 15_000, async () => {
    const result = await rawRequest(victorialogs, `/select/logsql/query?${parameters}`);
    assert.ok(result.ok, result.text);
    const rows = result.text.trim().split('\n').filter(Boolean).map((line) => {
      const event = JSON.parse(line);
      if (event._time) event._time = new Date(event._time).toISOString();
      return Object.fromEntries(Object.entries(event).filter(([name]) => fieldNames.has(name)));
    });
    assert.deepEqual(rows.sort(compareIDs), expected);
  });
}

async function observe(base, { path, method, body }, project) {
  const response = await rawRequest(base, path, { method, body });
  if (!response.ok) return { status: response.status, error: response.text };
  const payload = JSON.parse(response.text);
  return project(payload);
}

export function aggregationCase({ index, documents, fields, checks, requirement, source }) {
  const tag = index;
  const events = documents.map((document, i) => ({
    '@timestamp': '2026-01-02T00:00:00.000Z', ...document,
    event_id: String(i + 1), fixture: tag,
  }));
  const dataset = {
    index, tag, events, extraFieldTypes: fields,
    baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
  };
  const requests = checks.map(({ body, params, cursorFrom }) => ({
    method: 'POST',
    path: `/${index}/_search${params ? `?${new URLSearchParams(params)}` : ''}`,
    body: {
      ...body,
      query: { bool: { filter: [{ term: { fixture: tag } }, ...(body.query ? [body.query] : [])] } },
    },
    ...(cursorFrom && { cursorFrom }),
  }));
  async function observeAll(base, side) {
    const outcomes = [];
    for (const [i, query] of requests.entries()) {
      try {
        const { cursorFrom } = query;
        if (cursorFrom) {
          const after = outcomes[cursorFrom.request]?.after_key;
          assert.ok(after, `Request ${cursorFrom.request + 1} did not return an after_key`);
          const composite = query.body.aggs[cursorFrom.aggregation].composite;
          const body = structuredClone(query.body);
          body.aggs[cursorFrom.aggregation].composite = { ...composite, after };
          query.replayedAfter ??= {};
          query.replayedAfter[side] = after;
          outcomes.push(await observe(base, { ...query, body }, checks[i].project));
        } else {
          outcomes.push(await observe(base, query, checks[i].project));
        }
      } catch (error) {
        outcomes.push({ error: error.message });
      }
    }
    return outcomes;
  }
  return {
    requirement,
    source: {
      ...source,
      fixtureIsolation: 'Dedicated Elasticsearch index and deterministic IDs. Both backends add a fixture-tag filter to isolate tests sharing the default VictoriaLogs tenant.',
    },
    rest: ({ elasticsearch, adapter, victorialogs }) => compareREST({
      setupBaseline: async () => {
        await seedElasticsearch(elasticsearch, dataset);
        await verifyReference(elasticsearch, index, events);
      },
      setupCandidate: async () => {
        await defineLogMappings(adapter, dataset);
        await seedVictoriaLogs(victorialogs, dataset);
        await verifyCandidate(victorialogs, tag, events);
      },
      runBaseline: () => observeAll(elasticsearch, 'baseline'),
      runCandidate: () => observeAll(adapter, 'candidate'),
      expectations: checks.map(({ expected }) => expected),
      requests,
    }),
  };
}

export const integerTotal = { rest_total_hits_as_int: 'true' };
export const pick = (obj, keys) => Object.fromEntries(keys.map((key) => [key, obj?.[key] ?? null]));
export const yamlFalse = (value) => value == null || /^(?:false|0)?$/i.test(String(value));
