import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import { assertVictoriaRows, ndjson, rawRequest, request, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const start = '2026-02-08T00:00:00.000Z';
const end = '2026-02-08T00:02:00.000Z';
const rowsPerStream = 64;
const streams = 96;
const tag = 'compat-stream-fields-perf';
const manual = '{app="KEK"}';
const ordinary = 'app:="KEK"';
const benchmarkTenant = { AccountID: '551', ProjectID: '1' };

async function query(base, filter, pipe, headers) {
  const params = new URLSearchParams({ query: filter + pipe, start, end });
  const result = await rawRequest(base, '/select/logsql/query?' + params, { headers });
  assert.ok(result.ok, result.text);
  return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}

async function ingest(base, rows, streamFields, headers) {
  const response = await rawRequest(base, '/insert/jsonline?_stream_fields=' + streamFields, {
    method: 'POST', headers: { 'content-type': 'application/x-ndjson', ...headers }, body: ndjson(rows),
  });
  assert.ok(response.ok, response.text);
}

const row = (fixture, app, event_id, offset = 0) => ({
  _time: new Date(Date.parse(start) + offset).toISOString(), _id: event_id, event_id, fixture, app, _msg: 'synthetic event',
});
const exact = (fixture) => `fixture:=${JSON.stringify(fixture)}`;
const countPipe = ' | stats count() as doc_count';
const idsPipe = ' | fields event_id';

async function count(base, filter, headers) {
  return Number((await query(base, filter, countPipe, headers))[0]?.doc_count ?? 0);
}

async function seedPerformance(base) {
  const expected = streams * rowsPerStream;
  if ((await count(base, exact(tag), benchmarkTenant)) === 0) {
    for (let first = 0; first < streams; first += 16) {
      const rows = [];
      for (let i = first; i < first + 16; i++) {
        const app = i === 0 ? 'KEK' : `other-${i}`;
        for (let j = 0; j < rowsPerStream; j++) rows.push(row(tag, app, `perf-${i}-${j}`, j));
      }
      await ingest(base, rows, 'fixture,app', benchmarkTenant);
    }
  }
  await waitUntil('performance dataset and stream index', 25_000, async () => {
    assert.equal(await count(base, exact(tag), benchmarkTenant), expected);
    assert.equal(await count(base, `${manual} AND ${exact(tag)}`, benchmarkTenant), rowsPerStream);
  });
}

async function measurePerformance(traffic, victorialogs, report) {
  await seedPerformance(victorialogs);
  const base = traffic + '/native';
  const filters = { ordinary: `${exact(tag)} AND ${ordinary}`, selected: `${manual} AND ${exact(tag)}` };
  const expectedIDs = Array.from({ length: rowsPerStream }, (_, i) => `perf-0-${i}`).sort();
  const values = { ordinary: [], selected: [] };
  report.performance = { streams, rowsPerStream, window: { start, end }, samples: values };
  for (let i = -1; i < 3; i++) {
    const order = i % 2 ? ['selected', 'ordinary'] : ['ordinary', 'selected'];
    for (const lane of order) {
      const filter = filters[lane];
      const before = (await trafficRequests(traffic, 'native')).length;
      const began = performance.now();
      const ids = (await query(base, filter, idsPipe, benchmarkTenant)).map(({ event_id }) => event_id).sort();
      const elapsedMs = performance.now() - began;
      const backend = (await trafficRequests(traffic, 'native')).slice(before);
      const doc_count = await count(base, filter, benchmarkTenant);
      const [stats] = await query(base, filter, idsPipe + ' | query_stats', benchmarkTenant);
      assert.deepEqual(ids, expectedIDs, JSON.stringify({ filter, backend, doc_count, stats }));
      assert.equal(doc_count, expectedIDs.length);
      assert.equal(backend.length, 1);
      assert.equal(backend[0].rows, expectedIDs.length);
      if (i >= 0) values[lane].push({ filter, ids, doc_count, elapsedMs, backend: backend[0], stats });
    }
  }
  for (const [i, selected] of values.selected.entries()) {
    const control = values.ordinary[i].stats;
    assert.ok(Number(selected.stats.BlocksProcessed) < Number(control.BlocksProcessed) ||
      Number(selected.stats.RowsProcessed) < Number(control.RowsProcessed),
    JSON.stringify({ selected: selected.stats, control }));
  }
  for (const [lane, samples] of Object.entries(values)) {
    const summary = samples.map(({ elapsedMs, backend, stats }) =>
      [Number(stats.BlocksProcessed), Number(stats.RowsProcessed), backend.rows, Number(elapsedMs.toFixed(2))]);
    console.log(`${lane}: ${JSON.stringify(summary)} [blocks, processed rows, transferred rows, ms]`);
  }
}

async function verifyIngestion(traffic, victorialogs, adapter, report) {
  const fixture = 'compat-stream-fields-unlabeled';
  const where = exact(fixture);
  if ((await count(victorialogs, where)) === 0) {
    await ingest(victorialogs, [row(fixture, 'KEK', 'current')], 'fixture,app');
    await ingest(victorialogs, [row(fixture, 'KEK', 'legacy', 1)], 'fixture');
  }
  await waitUntil(fixture, 25_000, async () => {
    const window = { start, end, idField: '_id' };
    await assertVictoriaRows(victorialogs, where, ['current', 'legacy'], window);
    // Match the exact backend filters of the unconfigured and configured adapters.
    await assertVictoriaRows(victorialogs, '"app":="KEK"', ['current', 'legacy'], window);
    await assertVictoriaRows(victorialogs, manual, ['current'], window);
  });
  const evidence = report.ingestion = { queries: {}, adapters: {} };
  const base = traffic + '/native';
  for (const [name, filter] of Object.entries({ ordinary: `${where} AND ${ordinary}`, selected: `${manual} AND ${where}` })) {
    const ids = (await query(base, filter, idsPipe)).map(({ event_id }) => event_id).sort();
    assert.deepEqual(ids, name === 'ordinary' ? ['current', 'legacy'] : ['current']);
    evidence.queries[name] = { filter, ids, doc_count: await count(base, filter) };
  }
  const route = '/logs/_search';
  const body = { size: 20, track_total_hits: true, query: { bool: { filter: [
    { term: { 'app.keyword': 'KEK' } },
    { range: { '@timestamp': { gte: start, lt: end } } },
  ] } } };
  const URLs = { candidate: adapter, baseline: 'http://adapter-baseline:9200' };
  await waitUntil('unconfigured control adapter', 35_000, async () => assert.ok((await rawRequest(URLs.baseline, '/')).ok));
  for (const [name, url] of Object.entries(URLs)) {
    const before = (await trafficRequests(traffic, name)).length;
    const { hits } = await request(url, route, { method: 'POST', body });
    const ids = hits.hits.map(({ _id }) => _id).sort();
    const expected = name === 'baseline' ? ['current', 'legacy'] : ['current'];
    const requests = (await trafficRequests(traffic, name)).slice(before).filter(({ path }) => path === '/select/logsql/query');
    evidence.adapters[name] = { route, body, ids, total: hits.total, requests };
    assert.deepEqual(ids, expected, JSON.stringify({ name, requests }));
    assert.deepEqual(hits.total, { value: expected.length, relation: 'eq' });
    assert.ok(requests.length);
    assert.ok(requests.every(({ query }) => query.includes(manual) === (name === 'candidate')));
  }
}

export function measureStreamFields(traffic, victorialogs, adapter, report) {
  return report.mode === '--performance'
    ? measurePerformance(traffic, victorialogs, report)
    : verifyIngestion(traffic, victorialogs, adapter, report);
}
