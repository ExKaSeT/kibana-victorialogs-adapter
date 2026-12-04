import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import { ndjson, rawRequest, request, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const start = '2026-03-09T00:00:00.000Z';
const end = '2026-03-09T00:01:00.000Z';
const streams = 64;
const rowsPerStream = 256;
const matchRows = 64;
const value = 'exact needle';
const field = 'keyword_bench';
const totalRows = streams * rowsPerStream;
const expectedIDs = Array.from({ length: matchRows }, (_, n) => `kw-bench-0-${n}`).sort();

async function native(base, query) {
  const params = new URLSearchParams({ query, start, end });
  const result = await rawRequest(base, '/select/logsql/query?' + params);
  assert.ok(result.ok, result.text);
  return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}

function fixtureRow(stream, row) {
  const event_id = `kw-bench-${stream}-${row}`;
  return {
    _id: event_id, event_id,
    _time: new Date(Date.parse(start) + row).toISOString(),
    bench_stream: `stream-${stream}`,
    [field]: stream === 0 && row < matchRows ? value : `other ${stream} ${row}`,
    payload: `synthetic row ${stream}/${row} `.repeat(16),
  };
}

export async function seedBenchmark(store) {
  const rows = async () => Number((await native(store, '* | stats count() as count'))[0]?.count ?? 0);
  if (!(await rows())) {
    for (let startStream = 0; startStream < streams; startStream += 8) {
      const fixture = [];
      for (let s = startStream; s < startStream + 8; s++) {
        for (let j = 0; j < rowsPerStream; j++) fixture.push(fixtureRow(s, j));
      }
      const result = await rawRequest(store, '/insert/jsonline?_stream_fields=bench_stream', {
        method: 'POST', headers: { 'content-type': 'application/x-ndjson' }, body: ndjson(fixture),
      });
      assert.ok(result.ok, result.text);
    }
  }
  await waitUntil('keyword benchmark fixture', 25_000, async () => assert.equal(await rows(), totalRows));
}

function checkNativeBuckets(rows, label, keyField) {
  const groups = rows.map((row) => [row[keyField], Number(row.count)]);
  assert.equal(groups.length, totalRows - matchRows + 1, label);
  assert.equal(groups.reduce((sum, [, count]) => sum + count, 0), totalRows, label);
  assert.deepEqual(groups.filter(([, count]) => count !== 1), [[value, matchRows]], label);
  assert.equal(new Set(groups.map(([key]) => key)).size, groups.length, label);
  return groups.sort(([a], [b]) => a.localeCompare(b));
}

async function adapterSample(url, lane, traffic, body, kind) {
  const offset = (await trafficRequests(traffic, lane)).length;
  const response = await request(url, '/logs/_search', { method: 'POST', body });
  const requests = (await trafficRequests(traffic, lane)).slice(offset).filter(({ path }) => path === '/select/logsql/query');
  const ids = response.hits.hits.map(({ _id }) => _id).sort();
  const expectedTotal = kind === 'filter' ? matchRows : totalRows;
  assert.deepEqual(ids, kind === 'filter' ? expectedIDs : []);
  assert.deepEqual(response.hits.total, { value: expectedTotal, relation: 'eq' });
  assert.ok(requests.some(({ query }) => /\|\s*stats\s+count\(\)/.test(query)), JSON.stringify(requests));
  const read = requests.find(({ query }) => !/\|\s*stats\s+count\(\)/.test(query));
  assert.ok(read, JSON.stringify(requests));
  if (lane === 'baseline') {
    assert.match(read.query, /\|\s*copy\b/);
    if (kind === 'filter') assert.match(read.query, /\|\s*filter\b/);
  } else {
    assert.doesNotMatch(read.query, /\|\s*(?:copy|delete)\b|keyword_bench\.keyword/);
    assert.match(read.query, kind === 'filter' ? /^"?keyword_bench"?:~/ : /\|\s*stats by \("?keyword_bench"?\)/);
  }
  const buckets = response.aggregations?.top_values.buckets.map(({ key, doc_count }) => [key, doc_count]);
  if (kind === 'aggregation') {
    assert.equal(buckets.length, 10);
    assert.deepEqual(buckets[0], [value, matchRows]);
    assert.ok(buckets.slice(1).every(([, count]) => count === 1), JSON.stringify(buckets));
  }
  return { ids, total: response.hits.total, ...(buckets && { buckets }), read, requests };
}

async function nativeSample(base, captured, kind, keyField) {
  const { query } = captured.read;
  const started = performance.now();
  const rows = await native(base, query);
  const elapsedMs = performance.now() - started;
  let buckets;
  if (kind === 'filter') assert.deepEqual(rows.map(({ event_id }) => event_id).sort(), expectedIDs);
  else buckets = checkNativeBuckets(rows, query, keyField);
  const [stats] = await native(base, query + ' | query_stats');
  for (const name of ['RowsProcessed', 'BytesReadTotal', 'QueryDurationNsecs']) {
    assert.ok(Number.isFinite(Number(stats?.[name])), JSON.stringify(stats));
  }
  return { sample: { elapsedMs, stats }, buckets };
}

const median = (values) => values.toSorted((a, b) => a - b)[Math.floor(values.length / 2)];

function medians(samples) {
  return {
    RowsProcessed: median(samples.map(({ stats }) => Number(stats.RowsProcessed))),
    BytesReadTotal: median(samples.map(({ stats }) => Number(stats.BytesReadTotal))),
    queryMs: median(samples.map(({ stats }) => Number(stats.QueryDurationNsecs) / 1e6)),
    clientMs: median(samples.map(({ elapsedMs }) => elapsedMs)),
  };
}

async function measureCase({ adapter, oldAdapter, traffic, kind, body, report }) {
  const old = await adapterSample(oldAdapter, 'baseline', traffic, body, kind);
  const candidate = await adapterSample(adapter, 'candidate', traffic, body, kind);
  assert.equal(candidate.read.start, old.read.start);
  assert.equal(candidate.read.end, old.read.end);
  assert.deepEqual(candidate.buckets, old.buckets);
  const captured = { old, candidate };
  const samples = { old: [], candidate: [] };
  const evidence = { body, captured, samples };
  report[kind] = evidence;
  for (let i = -1; i < 5; i++) {
    const order = i % 2 !== 0 ? ['candidate', 'old'] : ['old', 'candidate'];
    const buckets = {};
    for (const lane of order) {
      const keyField = lane === 'old' ? field + '.keyword' : field;
      const result = await nativeSample(traffic + '/native', captured[lane], kind, keyField);
      buckets[lane] = result.buckets;
      if (i >= 0) samples[lane].push(result.sample);
    }
    assert.deepEqual(buckets.old, buckets.candidate);
  }
  evidence.median = { old: medians(samples.old), candidate: medians(samples.candidate) };
  evidence.delta = Object.fromEntries(Object.entries(evidence.median.candidate).map(
    ([metric, current]) => [metric, current - evidence.median.old[metric]],
  ));
  console.log(kind, JSON.stringify({ median: evidence.median, delta: evidence.delta }));
}

export async function measureKeywordRewrite({ adapter, oldAdapter, traffic, report }) {
  const timestamp = { range: { '@timestamp': { gte: start, lt: end } } };
  const virtual = field + '.keyword';
  const filter = {
    size: 100, track_total_hits: true, query: { bool: { filter: [
      timestamp, { wildcard: { [virtual]: { value: 'exact needl?' } } },
    ] } },
  };
  const aggregation = {
    size: 0, track_total_hits: true, query: timestamp,
    aggs: { top_values: { terms: { field: virtual, size: 10 } } },
  };
  const benchmark = { fixture: { streams, rowsPerStream, matchRows, start, end } };
  report.benchmark = benchmark;
  for (const [kind, body] of Object.entries({ filter, aggregation })) {
    await measureCase({ adapter, oldAdapter, traffic, report: benchmark, kind, body });
  }
}
