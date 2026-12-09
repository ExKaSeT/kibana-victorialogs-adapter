import assert from 'node:assert/strict';
import { defineLogMappings, rawRequest, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { compareREST, observeUnsupportedLogPage, unsupportedLogPage } from './rest-case.mjs';

const directory = 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/search';
export const paginationSource = {
  sha: '104cb8651ae63460f8147c582dcdbf5c38451712',
  file: `${directory}/90_search_after.yml`,
  name: 'date; date_nanos',
  variant: 'ported',
  otherFiles: [`${directory}/110_field_collapsing.yml`, `${directory}/30_limits.yml`],
  note: 'Preserves the original date formats, numeric and formatted cursors, collapse and offset errors. Adds stable document IDs, fixture filtering, an exhausted cursor page and ordinary offsets.',
};

function corpus(name, rows, baseFieldTypes) {
  const index = `compat-pg-${name}`;
  return {
    index, tag: index, baseFieldTypes: { ...baseFieldTypes, fixture: 'keyword', event_id: 'keyword', '@timestamp': 'date_nanos' },
    events: rows.map(([event_id, source], i) => ({
      ...source, event_id, fixture: index,
      '@timestamp': source.timestamp ? `${source.timestamp.replace(' ', 'T')}Z` : `2026-01-18T00:00:0${i + 1}Z`,
    })),
  };
}

const offset = corpus('offset', [
  ['1', { id: 1, age: 18, foo: 'bar' }], ['42', { id: 42, age: 18, foo: 'bar' }],
  ['172', { id: 172, age: 24, foo: 'bar' }],
], { id: 'integer', age: 'integer', foo: 'keyword' });

const collapse = corpus('collapse', [
  [1, 1, 'A', 10], [2, 1, 'B', 6], [3, 1, 'A', 24], [4, 25, 'B', 10], [5, 25, 'A', 5], [6, 3, 'B', 36],
].map(([id, numeric_group, tag, sort]) => [String(id), { numeric_group, tag, sort }]),
{ numeric_group: 'integer', tag: 'keyword', sort: 'integer' });

function dateCorpus(type, older, newer, olderSort, newerSort) {
  return {
    ...corpus(type === 'date' ? 'millis' : 'nanos', [['older', { timestamp: older }], ['newer', { timestamp: newer }]], {
      timestamp: { type, format: `yyyy-MM-dd HH:mm:ss.${type === 'date' ? 'SSS' : 'SSSSSS'}` },
    }),
    olderSort, newerSort,
  };
}

const dates = [
  dateCorpus('date', '2019-10-21 00:30:04.828', '2019-10-21 08:30:04.828', '1571617804828', '1571646604828'),
  dateCorpus('date_nanos', '2019-10-21 00:30:04.828740', '2019-10-21 08:30:04.828733', '1571617804828740000', '1571646604828733000'),
];

function search(name, dataset, body, expected, { query = '', unsupported } = {}) {
  return {
    name, path: `/${dataset.index}/_search${query}`, method: 'POST',
    body: { query: { term: { fixture: dataset.tag } }, ...body }, expected, unsupported,
  };
}

function success(total, hits, asInt = false) {
  return { status: 200, total: asInt ? total : { value: total, relation: 'eq' }, hits };
}

const intTotal = '?rest_total_hits_as_int=true';
const hit = (id, sort, extra = {}) => ({ id, eventID: id, sort, ...extra });

function dateCases(dataset) {
  const { events: [older, newer], olderSort, newerSort, index } = dataset;
  return [
    ['first', undefined, newer, newerSort],
    ['numeric cursor', JSON.rawJSON(newerSort), older, olderSort],
    ['formatted cursor', newer.timestamp, older, olderSort],
    ['exhausted cursor', JSON.rawJSON(olderSort)],
  ].map(([name, after, event, sort]) => search(`${index} ${name}`, dataset, {
    size: 1, sort: [{ timestamp: 'desc' }], ...(after !== undefined && { search_after: [after] }),
  }, success(2, event ? [hit(event.event_id, [Number.isSafeInteger(Number(sort)) ? Number(sort) : { integer: sort }],
    { index, timestamp: event.timestamp })] : []), { unsupported: /Sorting by "timestamp"/ }));
}

function paginationCases() {
  const records = [hit('172', [24, 172]), hit('42', [18, 42]), hit('1', [18, 1])];
  const offsets = [0, 1, 2, 3, 10].map((from) => search(`from ${from}`, offset, {
    from, size: 1, sort: [{ age: 'desc' }, { id: 'desc' }],
  }, success(3, records.slice(from, from + 1)), { unsupported: from ? /\bfrom\b/ : /Sorting by "age"/ }));
  return [
    ...offsets,
    search('field collapsing and from', collapse, { from: 2, collapse: { field: 'numeric_group' }, sort: [{ sort: 'desc' }] },
      success(6, [hit('4', [10], { index: collapse.index, group: [25], innerHits: false })], true),
      { query: intTotal, unsupported: /\bfrom\b/ }),
    search('request window limits', offset, {}, { status: 400, error: true }, { query: `${intTotal}&from=10000` }),
    search('negative URL offset', offset, {}, { status: 400, error: true }, { query: `${intTotal}&from=-1` }),
    search('negative body offset', offset, { from: -1 }, { status: 400, error: true }, { query: intTotal }),
    ...dates.flatMap(dateCases),
  ];
}

async function observe(base, { method, path, body, name }, unsupported) {
  const response = await rawRequest(base, path, { method, body });
  if (unsupported) return observeUnsupportedLogPage(response, unsupported);
  if (!response.ok) {
    const pattern = name === 'request window limits' ? /Result window is too large.*\[10000\].*\[10010\]/s
      : /\[from\] parameter cannot be negative but was \[-1\]/;
    return { status: response.status, error: pattern.test(response.text) || response.text };
  }
  const payload = JSON.parse(response.text, (key, value, context) =>
    typeof value === 'number' && Number.isInteger(value) && !Number.isSafeInteger(value) ? { integer: context.source } : value);
  const sortDate = body.sort?.[0]?.timestamp;
  const hits = payload.hits?.hits?.map((row) => ({
    id: row._id, eventID: row._source?.event_id, sort: row.sort,
    ...(sortDate && { index: row._index, timestamp: row._source?.timestamp }),
    ...(body.collapse && { index: row._index, group: row.fields?.numeric_group, innerHits: Boolean(row.inner_hits) }),
  }));
  return { status: response.status, total: payload.hits?.total, hits: hits ?? null };
}

export function paginationREST({ elasticsearch, adapter, victorialogs }) {
  const datasets = [offset, collapse, ...dates];
  const cases = paginationCases();
  const requests = cases.map(({ expected, unsupported, ...request }) => ({ ...request, body: JSON.stringify(request.body) }));
  return compareREST({
    setupBaseline: () => Promise.all(datasets.map((dataset) => seedElasticsearch(elasticsearch, dataset))),
    setupCandidate: async () => {
      for (const dataset of datasets) {
        await defineLogMappings(adapter, dataset);
        await seedVictoriaLogs(victorialogs, { ...dataset, documentIDs: true });
        const query = new URLSearchParams({ query: `fixture:"${dataset.tag}"` });
        await waitUntil(`VictoriaLogs ${dataset.tag}`, 15_000, async () => {
          const result = await rawRequest(victorialogs, `/select/logsql/query?${query}`);
          assert.ok(result.ok, result.text);
          const ids = result.text.trim().split('\n').filter(Boolean).map((line) => {
            const { _id, event_id } = JSON.parse(line);
            return [_id, event_id];
          }).sort();
          assert.deepEqual(ids, dataset.events.map(({ event_id }) => [event_id, event_id]).sort());
        });
      }
    },
    runBaseline: () => Promise.all(cases.map((item) => observe(elasticsearch, item))),
    runCandidate: () => Promise.all(cases.map((item) => observe(adapter, item, item.unsupported))),
    expectations: cases.map(({ expected }) => expected),
    candidateExpectations: cases.map(({ expected, unsupported }) => unsupported ? unsupportedLogPage : expected),
    requests,
  });
}
