import { isDeepStrictEqual } from 'node:util';
import { setTimeout as delay } from 'node:timers/promises';
import { rawRequest } from './fixture.mjs';
import { observeUnsupportedLogPage, unsupportedLogPage } from './rest-case.mjs';

export const searchAfterSource = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  file: 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/search/90_search_after.yml',
  name: 'search with search_after parameter',
  variant: 'ported',
};

const documents = [
  { id: 1, foo: 'bar', age: 18 },
  { id: 42, foo: 'bar', age: 18 },
  { id: 172, foo: 'bar', age: 24 },
];
const tenant = { AccountID: '17', ProjectID: '25' };
const pages = [
  { hit: { _index: 'test', _id: '172', sort: [24, 172] } },
  { after: [24, 172], hit: { _index: 'test', _id: '42', sort: [18, 42] } },
  { after: [18, 42], hit: { _index: 'test', _id: '1', sort: [18, 1] } },
  { after: [18, 1] },
];
const path = '/test/_search?rest_total_hits_as_int=true';
const expectations = pages.map(({ hit }) => ({
  total: 3,
  length: hit ? 1 : 0,
  hits: hit ? [hit] : [],
}));

async function http(base, method, path, body, headers) {
  const request = { method, path, body, headers };
  const response = await fetch(new URL(path, base), {
    method,
    body,
    headers,
    signal: AbortSignal.timeout(10_000),
  }).catch((cause) => {
    throw Object.assign(new Error(`${method} ${path}: ${cause.message}`, { cause }), { request });
  });
  const payload = await response.text();
  if (!response.ok) {
    throw Object.assign(new Error(`${method} ${path}: HTTP ${response.status}: ${payload}`), {
      request,
      response: { status: response.status, body: payload },
    });
  }
  return payload;
}

function json(base, method, path, body) {
  return http(base, method, path, JSON.stringify(body), { 'content-type': 'application/json' });
}

async function seedElasticsearch(base) {
  const exists = await http(base, 'HEAD', '/test').then(() => true, (error) => {
    if (error.response?.status === 404) return false;
    throw error;
  });
  if (!exists) {
    await json(base, 'PUT', '/test');
    for (const document of documents) {
      await json(base, 'PUT', `/test/_doc/${document.id}`, document);
    }
    await json(base, 'POST', '/test/_refresh');
  }
  const request = { method: 'POST', path: '/test/_search', body: { size: 4, sort: [{ id: 'asc' }] } };
  const payload = await json(base, request.method, request.path, request.body);
  const actual = JSON.parse(payload).hits.hits.map((hit) => ({ id: hit._id, source: hit._source }));
  const expected = documents.map((document) => ({ id: String(document.id), source: document }));
  if (!isDeepStrictEqual(actual, expected)) {
    throw fixtureError('Elasticsearch index', request, expected, actual);
  }
}

async function seedVictoriaLogs(base) {
  const request = { method: 'GET', path: '/select/logsql/query?query=*&limit=4', headers: tenant };
  const records = documents.map((document, index) => ({
    ...document,
    _id: String(document.id),
    _time: `2026-01-01T00:00:0${index + 1}Z`,
  }));
  const expected = records.map(({ _id, id, foo, age, _time }) => ({ _id, id: String(id), foo, age: String(age), _time }));
  const existing = await readLogs(base, request);
  if (isDeepStrictEqual(existing, expected)) return;
  if (existing.length) throw fixtureError('VictoriaLogs tenant', request, expected, existing);

  const ndjson = `${records.map((record) => JSON.stringify(record)).join('\n')}\n`;
  await http(base, 'POST', '/insert/jsonline', ndjson, {
    ...tenant,
    'content-type': 'application/x-ndjson',
  });
  await waitForLogs(base, request, expected);
}

async function readLogs(base, request) {
  const payload = await http(base, request.method, request.path, undefined, request.headers);
  return payload.trim().split('\n').filter(Boolean)
    .map((line) => {
      const { _id, id, foo, age, _time } = JSON.parse(line);
      return { _id, id, foo, age, _time };
    })
    .sort((a, b) => Number(a.id) - Number(b.id));
}

async function waitForLogs(base, request, expected) {
  const deadline = Date.now() + 20_000;
  let actual;
  do {
    actual = await readLogs(base, request);
    if (isDeepStrictEqual(actual, expected)) return;
    await delay(250);
  } while (Date.now() < deadline);

  throw fixtureError('VictoriaLogs tenant', request, expected, actual);
}

function fixtureError(target, request, expected, actual) {
  return Object.assign(new Error(`${target} does not contain the expected fixture`), { request, expected, actual });
}

function searchRequests() {
  return pages.map(({ after }) => ({
    method: 'POST',
    path,
    body: {
      size: 1,
      query: { match: { foo: 'bar' } },
      sort: [{ age: 'desc' }, { id: 'desc' }],
      ...(after && { search_after: after }),
    },
  }));
}

async function observePage(base, request) {
  const payload = await json(base, request.method, request.path, request.body);
  let result;
  try {
    result = JSON.parse(payload);
  } catch (error) {
    error.response = { body: payload };
    throw error;
  }
  const hits = result?.hits;
  const records = hits?.hits;
  return {
    total: hits?.total ?? null,
    length: Array.isArray(records) ? records.length : null,
    hits: Array.isArray(records) ? records.map((hit) => ({
      _index: hit?._index ?? null,
      _id: hit?._id ?? null,
      sort: hit?.sort ?? null,
    })) : null,
    ...(result?.error && { error: result.error }),
  };
}

async function checkSetup(phase, seed, base) {
  try {
    await seed(base);
  } catch (error) {
    error.details = {
      phase,
      kind: 'setup',
      request: error.request,
      expected: error.expected,
      actual: error.actual ?? error.response,
    };
    throw error;
  }
}

async function checkSearch(phase, base) {
  const requests = searchRequests();
  const expectedPages = phase === 'baseline' ? expectations : pages.map(() => unsupportedLogPage);
  const actual = [];
  for (const request of requests) {
    try {
      if (phase === 'baseline') {
        actual.push(await observePage(base, request));
      } else {
        const { method, path, body } = request;
        const response = await rawRequest(base, path, { method, body });
        actual.push(observeUnsupportedLogPage(response, /Sorting by "age"/));
      }
    } catch (error) {
      actual.push({ error: error.message, response: error.response });
    }
  }
  const diff = expectedPages.flatMap((expected, index) =>
    isDeepStrictEqual(actual[index], expected) ? [] : [{ page: index + 1, expected, actual: actual[index] }]);
  if (diff.length) {
    throw Object.assign(new Error(`P0-ES-PAGE ${phase}: ${diff.length} of ${pages.length} pages differ`), {
      details: { phase, kind: 'assertion', requests, expected: expectedPages, actual, diff },
    });
  }
  return actual;
}

// Run against the dedicated Elasticsearch index and VictoriaLogs tenant.
export async function searchAfter({ elasticsearch, adapter, victorialogs }) {
  await checkSetup('baseline', seedElasticsearch, elasticsearch);
  const baseline = await checkSearch('baseline', elasticsearch);
  try {
    await checkSetup('candidate', async (base) => {
      await json(adapter, 'PUT', '/test', { mappings: { properties: { age: { type: 'long' }, id: { type: 'long' } } } });
      await seedVictoriaLogs(base);
    }, victorialogs);
    const candidate = await checkSearch('candidate', adapter);
    return { baseline, candidate, requests: searchRequests() };
  } catch (error) {
    error.details.baseline = baseline;
    throw error;
  }
}
