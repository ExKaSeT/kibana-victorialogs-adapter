// Run only on a fresh isolated R10 compose project. One request at a time.
import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import { defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const vl = 'http://victorialogs:9428';
const hosts = ['http://adapter-baseline:9200', 'http://adapter:9200'];
const traces = async k => (await trafficRequests(process.env.COMPAT_VL_TRAFFIC_URL,
  ['baseline', 'candidate'][k])).filter(r => r.path === '/select/logsql/query');
const start = Date.UTC(2026, 1, 1);
const N = 120000;
const tokens = ['Hello', 'Morning Birds Above Quiet Silver Water', 'Signal', 'Red Blue'];
const has = (i, j) => i % [7, 13, 17, 19][j] === 0;
const value = g => g === 95 ? undefined : g === 94 ? 'quoted"word\\end' : 'a' + g;
const output = '/artifacts/r10-' + Date.now() + '.jsonl';
console.log(output);

async function native(query) {
  const r = await rawRequest(vl, '/select/logsql/query?' + new URLSearchParams({ query }));
  assert.equal(r.status, 200);
  return r.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}
const count = async () => Number((await native('* | stats count() as n'))[0].n);
if (!process.argv.includes('--resume')) {
  assert.equal(await count(), 0);
  for (const host of hosts) await defineLogMappings(host, { index: 'compat-abc',
    baseFieldTypes: { '@timestamp': 'date', app: 'keyword', label: 'keyword', title: 'text', marker: 'keyword' } });
  for (let offset = 0; offset < N; offset += 5000) {
    const data = Array.from({ length: 5000 }, (_, j) => {
      const i = offset + j;
      const title = 'sample ' + i + ' ' + tokens.filter((_, k) => has(i, k)).join(' ') + ' word'.repeat(24);
      return { _time: new Date(start + i * 1000).toISOString(), _id: String(i),
        app: value(i % 96), label: value(i % 96), title, marker: i % 11 ? 'ok' : 'rare' };
    });
    assert.ok((await rawRequest(vl, '/insert/jsonline?_stream_fields=app&_time_field=_time',
      { method: 'POST', body: ndjson(data) })).ok);
  }
  await waitUntil('seed', 30000, async () => assert.equal(await count(), N));
  await new Promise(resolve => setTimeout(resolve, 10000));
}
assert.equal(await count(), N);

function scenario(mode, n, text) {
  const old = mode.startsWith('legacy');
  const stream = mode.endsWith('stream');
  const field = stream ? 'app' : 'label';
  const excluded = Array.from({ length: n }, (_, j) => value(j));
  const must_not = text ? tokens.map(title => ({ match_phrase: { title } })) : [];
  for (const v of excluded) must_not.push({ [old ? 'term' : 'match_phrase']: { [field]: v } });
  const ids = [], buckets = Array.from({ length: 35 }, (_, j) => [start + j * 3600000, 0]);
  for (let i = 0; i < N; i++) {
    if (i % 96 < n || (text && tokens.some((_, j) => has(i, j)))) continue;
    ids.push(i);
    buckets[Math.floor(i / 3600)][1]++;
  }
  return { mode, n, text, old, stream, ids, buckets, query: { bool: { must_not } },
    index: stream && !old ? 'logs' : 'compat-abc' };
}

async function request(s, kind, k) {
  const body = { size: kind === 'page' ? 20 : 0, track_total_hits: kind === 'count', query: s.query };
  if (kind === 'hist') body.aggs = { timeline: { date_histogram: { field: '@timestamp',
    fixed_interval: '1h', min_doc_count: 0, extended_bounds: { min: start, max: start + 34 * 3600000 } } } };
  if (kind === 'page') body.sort = [{ '@timestamp': 'desc' }, { _doc: 'desc' }];
  const t = performance.now();
  const r = await rawRequest(hosts[k], '/' + s.index + '/_search', { method: 'POST', body });
  const elapsed = performance.now() - t;
  assert.equal(r.status, 200);
  const data = JSON.parse(r.text);
  if (kind === 'hist') assert.deepEqual(data.aggregations.timeline.buckets.map(b => [b.key, b.doc_count]), s.buckets);
  if (kind === 'count') assert.equal(data.hits.total.value, s.ids.length);
  if (kind === 'page') assert.deepEqual(data.hits.hits.map(h => Number(h._id)), s.ids.slice(-20).reverse());
  return elapsed;
}

const verified = new Map();
async function verify(s, kind, k, row) {
  const filter = row.query.split(' | stats')[0];
  const plan = filter.includes(' not_in ') ? 'selector' : filter.includes(':in(') ? 'list'
    : filter.includes(':=') ? 'exact' : 'token';
  const wanted = s.old ? 'token' : !k ? 'exact'
    : s.stream && (kind !== 'page' || s.text) ? 'selector' : 'list';
  console.log(s.mode, s.n, s.text, kind, k, plan);
  assert.equal(plan, wanted);
  if (plan === 'token' || plan === 'exact') {
    assert.equal(filter.split('NOT ').length - 1, s.n + (s.text ? 4 : 0));
  }
  if (s.text && !s.old) {
    const pos = filter.indexOf('title');
    assert.ok(pos >= 0);
    assert.equal(pos > filter.indexOf(s.stream ? 'app' : 'label'), Boolean(k));
  }
  if (!verified.has(filter)) {
    const ids = (await native(filter + ' | fields _id')).map(x => Number(x._id)).sort((a,b) => a-b);
    assert.ok(ids.length === s.ids.length && ids.every((id,i) => id === s.ids[i]), 'full IDs');
    verified.set(filter, (await native(filter + ' | query_stats'))[0].RowsProcessed);
  }
  return { plan, rows: verified.get(filter) };
}

async function measure(s, kind) {
  const times = [[], []], first = [], offsets = [], plans = [], sample = [];
  for (const k of [0,1]) {
    const offset = (await traces(k)).length;
    first.push(await request(s, kind, k));
    const delta = (await traces(k)).slice(offset);
    assert.equal(delta.length, 1);
    sample.push(delta[0].query);
    plans.push(await verify(s, kind, k, delta[0]));
    offsets.push(offset + 1);
  }
  const reps = s.n === 95 ? 0 : 20;
  for (let i = 0; i < reps; i++) {
    for (const k of i % 2 ? [1,0] : [0,1]) times[k].push(await request(s, kind, k));
  }
  for (const k of [0,1]) {
    const calls = (await traces(k)).slice(offsets[k]);
    assert.equal(calls.length, reps);
    assert.ok(calls.every(r => r.query === sample[k] && r.status === 200));
  }
  const { mode, n, text } = s;
  appendFileSync(output, JSON.stringify({ mode, n, text, kind, plans, matches: s.ids.length, first, times }) + '\n');
}


// Separate the effects of casing, evaluation order and combining exclusions.
// Replay captured synthetic filters only. Keep the histogram suffix unchanged.
async function isolate(mode, n) {
  const s = scenario(mode, n, true);
  const plans = [];
  for (const k of [0,1]) {
    const offset = (await traces(k)).length;
    await request(s, 'hist', k);
    const calls = (await traces(k)).slice(offset);
    assert.equal(calls.length, 1);
    await verify(s, 'hist', k, calls[0]);
    plans.push(calls[0].query);
  }
  const [filter, suffix] = plans[0].split(' | stats');
  const nativeCase = filter.replace(/:i\(("[^"]+")\)/g, ':$1');
  assert.notEqual(filter, nativeCase);
  const parts = nativeCase.split(' AND ');
  assert.equal(parts.length, n + 4);
  const reordered = [...parts.slice(4), ...parts.slice(0,4)].join(' AND ');
  const queries = [plans[0], nativeCase + ' | stats' + suffix, reordered + ' | stats' + suffix, plans[1]];
  if (s.stream) {
    const list = 'NOT app:in(' + Array.from({ length: n }, (_, j) => JSON.stringify(value(j))).join(',') + ')';
    const row = plans[1].replace(/^\{[^}]+\}/, list);
    assert.notEqual(row, plans[1]);
    queries.splice(3, 0, row);
  }
  const times = queries.map(() => []);
  const expected = s.buckets.filter(([, count]) => count > 0);
  for (let i = -1; i < 40; i++) {
    const order = queries.map((_, j) => (j + Math.max(i, 0)) % queries.length);
    if (Math.floor(i / queries.length) % 2) order.reverse();
    for (const k of order) {
      const t = performance.now();
      const data = await native(queries[k]);
      const ms = performance.now() - t;
      assert.deepEqual(data.map(x => [Date.parse(x._time),Number(x.count)]).sort((a,b) => a[0]-b[0]), expected);
      if (i >= 0) times[k].push(ms);
    }
  }
  appendFileSync(output, JSON.stringify({mode,n,times}) + '\n');
}

if (process.argv.includes('--isolate')) {
  for (const mode of ['stream','field']) for (const n of [12,80]) await isolate(mode,n);
  process.exit(0);
}

for (const mode of ['legacy-stream','legacy-field','stream','field']) {
  for (const n of mode.startsWith('legacy') ? [12] : [95,12,80]) {
    for (const text of n === 95 || mode.startsWith('legacy') ? [false] : [false,true]) {
      const s = scenario(mode, n, text);
      for (const kind of ['hist','count','page']) await measure(s, kind);
    }
  }
}
