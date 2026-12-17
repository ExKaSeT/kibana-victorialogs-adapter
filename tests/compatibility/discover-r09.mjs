// Run on a fresh isolated R09 compose project. All requests are sequential.
import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import { defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const vl = 'http://victorialogs:9428';
const hosts = ['http://adapter-baseline:9200', 'http://adapter:9200'];
const start = Date.UTC(2026, 1, 1);
const N = 120000;
const hours = 35;
const output = '/artifacts/r09-' + Date.now() + '.jsonl';
const order = i => i % 2 ? [1, 0] : [0, 1];
const traces = async k => (await trafficRequests(process.env.COMPAT_VL_TRAFFIC_URL,
  ['baseline', 'candidate'][k])).filter(r => r.path === '/select/logsql/query');

async function native(query, bounds = {}) {
  const params = new URLSearchParams({ query });
  for (const key of ['start', 'end']) if (bounds[key]) params.set(key, bounds[key]);
  const r = await rawRequest(vl, '/select/logsql/query?' + params);
  assert.equal(r.status, 200, r.text);
  return r.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}
const count = async () => Number((await native('* | stats count() as n'))[0].n);
assert.equal(await count(), 0, 'use an empty disposable backend');
for (const host of hosts) await defineLogMappings(host, { index: 'compat-r09',
  baseFieldTypes: { '@timestamp': 'date', app: 'keyword', label: 'keyword', _msg: 'text' } });

function flags(i) {
  return { common: i % 2 === 0, rare: i % 17 === 0, signal: i % 3 !== 0,
    trace: i % 5 !== 0, drop: i % 7 === 0, ignore: i % 11 === 0,
    skip: i % 13 === 0, fuzzy: i % 19 === 0, wild: i % 29 === 0, dominant: i % 23 !== 0 };
}
for (let offset = 0; offset < N; offset += 5000) {
  const data = Array.from({ length: 5000 }, (_, j) => {
    const i = offset + j, f = flags(i), group = 'g' + (i % 96);
    return { _time: new Date(start + i * 1000).toISOString(), _id: String(i), app: group, label: group,
      _msg: [f.common ? 'Keep Common' : 'keep Common', f.rare ? 'Keep Rare' : 'keep Rare',
        f.signal ? 'Signal' : 'signal', f.trace ? 'Trace42' : 'Other',
        f.drop ? 'Drop Marker' : '', f.ignore ? 'Ignore42' : '', f.skip ? 'SkipToken' : '',
        f.fuzzy ? 'BadWord' : '', f.wild ? 'WildToken' : '', f.dominant ? 'Common Marker' : '',
        'word'.repeat(20), String(i)].join(' ') };
  });
  assert.ok((await rawRequest(vl, '/insert/jsonline?_stream_fields=app&_time_field=_time',
    { method: 'POST', body: ndjson(data) })).ok);
}
await waitUntil('seed', 30000, async () => assert.equal(await count(), N));
await new Promise(resolve => setTimeout(resolve, 10000));
assert.equal(await count(), N);

function scenario(mode, n, selectivity) {
  const stream = mode === 'stream', field = stream ? 'app' : 'label';
  const excluded = Array.from({ length: n }, (_, j) => 'g' + j);
  const dominant = selectivity === 'dominant';
  const phrase = selectivity === 'rare' ? 'Keep Rare' : 'Keep Common';
  const dropped = dominant ? 'Common Marker' : 'Drop Marker';
  const filter = dominant ? [] : [
    { regexp: { _msg: 'Trace[0-9]+' } }, { match_phrase: { _msg: phrase } }, { match: { _msg: 'Signal' } },
  ];
  const must_not = [
    { regexp: { _msg: 'Ignore[0-9]+' } }, { wildcard: { _msg: 'Wild*' } },
    { fuzzy: { _msg: 'BadWord' } }, { match_phrase: { _msg: dropped } },
    { match: { _msg: 'SkipToken' } },
    ...excluded.map(value => ({ match_phrase: { [field]: value } })),
  ];
  const ids = [], buckets = Array.from({ length: hours }, (_, j) => [start + j * 3600000, 0]);
  for (let i = 0; i < N; i++) {
    const f = flags(i);
    if (i % 96 < n || (dominant ? f.dominant : f.drop) || f.ignore || f.wild || f.fuzzy || f.skip) continue;
    if (!dominant && (!f[selectivity] || !f.signal || !f.trace)) continue;
    ids.push(i);
    buckets[Math.floor(i / 3600)][1]++;
  }
  assert.ok(ids.length > 20);
  // Both versions must use the same list/selector and case-sensitive expressions.
  // Spell out both expected orders so the benchmark fails if the actual plans
  // have no relevant difference or bypass the optimization.
  const quoted = excluded.map(value => JSON.stringify(value)).join(',');
  const prefix = stream ? '{app not_in (' + quoted + ')}' : 'NOT label:in(' + quoted + ')';
  const positiveRegex = dominant ? [] : ['_msg:~"Trace[0-9]+"'];
  const positiveWords = dominant ? [] : ['"_msg":"' + phrase + '"', '("_msg":"Signal")'];
  const negativeRegex = ['NOT _msg:~"Ignore[0-9]+"', 'NOT _msg:Wild*', 'NOT _msg:~"BadWord"'];
  const negativeWords = ['NOT "_msg":"' + dropped + '"', 'NOT ("_msg":"SkipToken")'];
  const filters = [
    [prefix, ...positiveRegex, ...positiveWords, ...negativeRegex, ...negativeWords].join(' AND '),
    [prefix, ...positiveWords, ...negativeWords, ...positiveRegex, ...negativeRegex].join(' AND '),
  ];
  assert.notEqual(filters[0], filters[1]);
  return { mode, n, selectivity, ids, buckets, filters, query: { bool: { filter, must_not } },
    index: stream ? 'logs' : 'compat-r09' };
}

async function request(s, kind, k) {
  const histogram = kind === 'hist' || kind === 'hist-empty';
  const body = { size: kind === 'page' ? 20 : 0, track_total_hits: kind === 'hist' || kind === 'count', query: s.query };
  if (histogram) {
    const date_histogram = { field: '@timestamp', fixed_interval: '1h', min_doc_count: 1 };
    if (kind === 'hist-empty') {
      date_histogram.min_doc_count = 0;
      date_histogram.extended_bounds = { min: start, max: start + (hours - 1) * 3600000 };
    }
    body.aggs = { timeline: { date_histogram } };
  }
  if (kind === 'page') body.sort = [{ '@timestamp': 'desc' }, { _doc: 'desc' }];
  const endpoint = kind === 'hist' ? '_async_search' : '_search';
  const t = performance.now();
  const r = await rawRequest(hosts[k], '/' + s.index + '/' + endpoint, { method: 'POST', body });
  const elapsed = performance.now() - t;
  assert.equal(r.status, 200, r.text);
  const json = JSON.parse(r.text), data = kind === 'hist' ? json.response : json;
  if (body.track_total_hits) {
    assert.equal(data.hits.total.relation, 'eq');
    assert.equal(data.hits.total.value, s.ids.length);
  }
  if (histogram) assert.deepEqual(data.aggregations.timeline.buckets.map(b => [b.key, b.doc_count]),
    kind === 'hist' ? s.buckets.filter(([, count]) => count > 0) : s.buckets);
  if (kind === 'page') assert.deepEqual(data.hits.hits.map(h => Number(h._id)), s.ids.slice(-20).reverse());
  return elapsed;
}

function signature(row) {
  return Object.fromEntries(['query', 'start', 'end', 'accountID', 'projectID', 'limit', 'status']
    .map(key => [key, row[key]]));
}

async function checkCalls(s, kind, k, offset, expected, repeats) {
  const calls = (await traces(k)).slice(offset);
  assert.equal(calls.length, repeats, 'one backend query per operation');
  for (const row of calls) {
    assert.equal(row.status, 200);
    if (expected) assert.deepEqual(signature(row), signature(expected));
    if (kind !== 'page') {
      const suffix = kind !== 'count' ? ' | stats by (_time:1h) count() as count' : ' | stats count() as count';
      assert.equal(row.query, s.filters[k] + suffix);
    }
    if (kind === 'page') assert.ok(row.query === s.filters[k] || row.query.startsWith(s.filters[k] + ' | '), row.query);
  }
  return calls;
}

async function verify(s) {
  const plans = {};
  for (const kind of ['hist', 'hist-empty', 'count', 'page']) {
    const pair = [];
    for (const k of [0, 1]) {
      const offset = (await traces(k)).length;
      await request(s, kind, k);
      const [row] = await checkCalls(s, kind, k, offset, null, 1);
      pair.push(row);
      if (kind === 'hist') {
        const ids = (await native(s.filters[k] + ' | fields _id', row)).map(x => Number(x._id)).sort((a,b) => a-b);
        assert.deepEqual(ids, s.ids, 'full IDs from the verified filter');
      }
    }
    const [before, after] = pair.map(signature);
    assert.deepEqual({ ...before, query: after.query }, after, 'same backend parameters');
    assert.equal(before.query.slice(s.filters[0].length), after.query.slice(s.filters[1].length),
      'same pipeline after the reordered filter');
    plans[kind] = pair;
  }
  return plans;
}

function stats(values) {
  const sorted = [...values].sort((a,b) => a-b);
  const mid = Math.floor(sorted.length / 2);
  return { median: sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2,
    p95: sorted[Math.ceil(sorted.length * 0.95) - 1] };
}

async function measure(s, kind, plans) {
  const times = [[], []], backend = [[], []];
  const seriesCount = kind === 'hist' ? 3 : 1;
  for (let series = 0; series < seriesCount; series++) {
    const warmOffsets = [(await traces(0)).length, (await traces(1)).length];
    for (let i = 0; i < 4; i++) for (const k of order(i + series)) await request(s, kind, k);
    for (const k of [0, 1]) await checkCalls(s, kind, k, warmOffsets[k], plans[k], 4);
    const offsets = [warmOffsets[0] + 4, warmOffsets[1] + 4];
    for (let i = 0; i < 20; i++) for (const k of order(i + series)) times[k].push(await request(s, kind, k));
    for (const k of [0, 1]) {
      const calls = await checkCalls(s, kind, k, offsets[k], plans[k], 20);
      backend[k].push(...calls.map(r => r.elapsedMs));
    }
  }
  const { mode, n, selectivity } = s;
  const result = { mode, n, selectivity, kind, matches: s.ids.length, queries: plans.map(signature),
    times, backend, stats: times.map(stats), backendStats: backend.map(stats) };
  appendFileSync(output, JSON.stringify(result) + '\n');
  console.log(mode, n, selectivity, kind, result.matches, result.stats, result.backendStats);
}

async function runScenario(s) {
  const plans = await verify(s);
  for (const kind of ['hist', 'count', 'page']) await measure(s, kind, plans[kind]);
}

for (const mode of ['stream', 'field']) {
  for (const n of [12, 80]) for (const selectivity of ['common', 'rare']) await runScenario(scenario(mode, n, selectivity));
  await runScenario(scenario(mode, 12, 'dominant'));
}
console.log(output);
