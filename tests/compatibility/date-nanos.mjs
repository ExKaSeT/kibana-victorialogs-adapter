import assert from 'node:assert/strict';
import { defineLogMappings, rawRequest, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { compareREST, observeUnsupportedLogPage, unsupportedLogPage } from './rest-case.mjs';

export const dateNanosSource = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  file: 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/search/240_date_nanos.yml',
  name: 'test sorting against date_nanos only fields',
  variant: 'ported',
  note: 'Original two documents and sort values in both directions. Fixture tags isolate the corpus. A third document shares the first timestamp and exercises the explicit secondary numeric key from the sort/pagination pattern.',
};

const index = 'compat-date-nanos-sort';
const start = '2018-10-29T12:12:12.';
const firstSort = '1540815132123456789';
const secondSort = '1540815132987654321';
const rows = [
  ['first', '123456789', 1, 'compat-nanos-original'],
  ['second', '987654321', 2, 'compat-nanos-original'],
  ['tie', '123456789', 3, 'compat-nanos-tie'],
];
const events = rows.map(([event_id, fraction, field, fixture]) => ({
  event_id, fixture, field, date: `${start}${fraction}Z`, '@timestamp': `${start}${fraction}Z`,
}));
const dataset = {
  index, events, baseFieldTypes: { event_id: 'keyword', fixture: 'keyword' },
  extraFieldTypes: { date: 'date_nanos', field: 'integer', '@timestamp': 'date_nanos' },
};

function sortRequest(direction, withTie) {
  return {
    method: 'POST', path: `/${index}/_search?rest_total_hits_as_int=true`,
    body: {
      ...(withTie ? { query: { terms: { fixture: ['compat-nanos-original', 'compat-nanos-tie'] } } }
        : { query: { term: { fixture: 'compat-nanos-original' } } }),
      sort: [{ date: direction }, ...(withTie ? [{ field: direction }] : [])],
    },
  };
}

function expectedHit(id, ...sort) {
  return { id, eventID: id, sort: sort.map((value) => typeof value === 'string' ? { integer: value } : value) };
}

async function observe(base, { method, path, body }) {
  const response = await rawRequest(base, path, { method, body });
  if (!response.ok) return { status: response.status, error: response.text };
  const result = JSON.parse(response.text, (key, value, context) => {
    if (typeof value !== 'number' || !Number.isInteger(value) || Number.isSafeInteger(value)) return value;
    assert.ok(context?.source, 'The REST runner needs JSON.parse source text for unsafe integers');
    return { integer: context.source };
  });
  return {
    status: response.status, total: result.hits?.total,
    hits: result.hits?.hits?.map(({ _id, _source, sort }) => ({ id: _id, eventID: _source?.event_id, sort })) ?? null,
  };
}

export function dateNanosSort({ elasticsearch, adapter, victorialogs }) {
  const requests = [sortRequest('desc', false), sortRequest('asc', false), sortRequest('desc', true), sortRequest('asc', true)];
  const first = expectedHit('first', firstSort);
  const second = expectedHit('second', secondSort);
  const descending = [expectedHit('second', secondSort, 2), expectedHit('tie', firstSort, 3), expectedHit('first', firstSort, 1)];
  const expectations = [[second, first], [first, second], descending, descending.toReversed()]
    .map((hits) => ({ status: 200, total: hits.length, hits }));
  return compareREST({
    setupBaseline: () => seedElasticsearch(elasticsearch, dataset),
    setupCandidate: async () => {
      await defineLogMappings(adapter, dataset);
      for (const tag of ['compat-nanos-original', 'compat-nanos-tie']) {
        const expected = events.filter(({ fixture }) => fixture === tag);
        await seedVictoriaLogs(victorialogs, { tag, events: expected, documentIDs: true });
        const query = new URLSearchParams({ query: `fixture:"${tag}"` });
        await waitUntil(`VictoriaLogs ${tag} fixture`, 15_000, async () => {
          const response = await rawRequest(victorialogs, `/select/logsql/query?${query}`);
          assert.ok(response.ok, response.text);
          const rows = response.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
          assert.deepEqual(rows.map(({ _id, event_id, date }) => [_id, event_id, date]).sort(),
            expected.map(({ event_id, date }) => [event_id, event_id, date]).sort());
        });
      }
    },
    runBaseline: () => Promise.all(requests.map((query) => observe(elasticsearch, query))),
    runCandidate: () => Promise.all(requests.map(async ({ method, path, body }) =>
      observeUnsupportedLogPage(await rawRequest(adapter, path, { method, body }), /Sorting by "date"/))),
    requests, expectations, candidateExpectations: requests.map(() => unsupportedLogPage),
  });
}
