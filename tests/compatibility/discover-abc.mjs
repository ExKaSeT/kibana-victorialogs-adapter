import assert from 'node:assert/strict';
import { defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';

const vl = 'http://victorialogs:9428';
const hosts = { A: 'http://original:9200', B: 'http://common:9200', C: 'http://insensitive:9200', D: 'http://sensitive:9200' };
const index = 'compat-abc';
const mixed = process.argv.includes('--mixed');
const spelling = i => mixed ? Math.floor(i / 96) % 4 : 0;
const rows = 120000;
const start = Date.UTC(2026, 1, 1);
const phrases = ['Hello', 'Morning Birds Above Quiet Silver Water', 'Signal', 'Red Blue'];
const matched = (i, j) => i % [7, 13, 17, 19][j] === 0;
const count = async () => Number(JSON.parse((await rawRequest(vl,
  '/select/logsql/query?query=' + encodeURIComponent('* | stats count() as n'))).text).n);
assert.equal(await count(), 0, 'Use an empty test project');
for (const host of Object.values(hosts)) {
  await defineLogMappings(host, { index, baseFieldTypes: {
    '@timestamp': 'date', app: 'keyword', label: 'keyword', title: 'text', marker: 'keyword',
  } });
}
for (let offset = 0; offset < rows; offset += 5000) {
  const batch = Array.from({ length: 5000 }, (_, j) => {
    const i = offset + j;
    const words = phrases.filter((_, k) => matched(i, k)).join(' ');
    return { _time: new Date(start + i * 1000).toISOString(), _id: String(i),
      app: 'a' + i % 96, label: 'a' + i % 96, marker: i % 11 ? undefined : 'yes',
      title: 'sample ' + i + ' ' + [words, words.toLowerCase(), words.toUpperCase(), words.toLowerCase().replace(/\b(\w)(\w)/g, (_, a, b) => a + b.toUpperCase())][spelling(i)] + ' word'.repeat(24) };
  });
  assert.ok((await rawRequest(vl, '/insert/jsonline?_stream_fields=app&_time_field=_time',
    { method: 'POST', body: ndjson(batch) })).ok);
}
await waitUntil('ingestion', 30000, async () => assert.equal(await count(), rows));

async function compare(n, terms, presence, kind = 'hist', field = 'app', positive = -1) {
  const must_not = [...phrases.slice(0, terms).map(title => ({ match_phrase: { title } })),
    ...Array.from({ length: n }, (_, i) => ({ term: { [field]: 'a' + i } }))];
  const filter = presence ? [{ exists: { field: 'marker' } }] : [];
  if (positive >= 0) filter.push({ match_phrase: { title: phrases[positive] } });
  const body = { size: kind === 'page' ? 20 : 0, track_total_hits: kind === 'count',
    query: { bool: { filter, must_not } } };
  if (kind === 'hist') body.aggs = { timeline: { date_histogram: { field: '@timestamp',
    fixed_interval: '1h', min_doc_count: 0, extended_bounds: { min: start, max: start + 34 * 3600000 } } } };
  if (kind === 'page') body.sort = [{ '@timestamp': 'desc' }, { _doc: 'desc' }];
  function reference(key) {
    const expected = Array.from({ length: 35 }, (_, i) => [start + i * 3600000, 0]);
    const ids = [];
    for (let i = 0; i < rows; i++) {
      if (i % 96 < n || (presence && i % 11)) continue;
      const visible = spelling(i) <= ({ A: 3, B: 2, C: 3, D: 0 })[key];
      if (positive >= 0 && !(visible && matched(i, positive))) continue;
      if (visible && phrases.slice(0, terms).some((_, k) => matched(i, k))) continue;
      expected[Math.floor(i / 3600)][1]++;
      ids.push(String(i));
    }
    return { expected, ids };
  }
  const refs = Object.fromEntries(Object.keys(hosts).map(k => [k, reference(k)]));
  const times = { A: [], B: [], C: [], D: [] };
  const orders = ['ABDC','BCAD','CDBA','DACB'];
  for (let r = -1; r < 32; r++) {
    for (const key of orders[Math.max(0, r) % 4]) {
      const { ids, expected } = refs[key];
      const t = performance.now();
      const result = await rawRequest(hosts[key], '/' + index + '/_search', { method: 'POST', body });
      const ms = performance.now() - t;
      assert.equal(result.status, 200, key + ' HTTP ' + result.status);
      const data = JSON.parse(result.text);
      if (kind === 'hist') assert.deepEqual(data.aggregations.timeline.buckets.map(b => [b.key, b.doc_count]), expected);
      if (kind === 'count') assert.equal(data.hits.total.value, ids.length);
      if (kind === 'page') assert.deepEqual(data.hits.hits.map(h => h._id), ids.slice(-20).reverse());
      if (r >= 0) times[key].push(ms);
    }
  }
  const wins = times.D.filter((v, i) => v < times.B[i]).length;
  const stats = Object.values(times).map(a => {
    a.sort((x, y) => x - y);
    return [((a[15] + a[16]) / 2), a[30]].map(v => +v.toFixed(2));
  });
  console.log(JSON.stringify({ kind, field, n, terms, presence, positive, mixed, matches: Object.values(refs).map(x => x.ids.length), stats, dWinsOverB: wins }));
}
for (const n of [0, 12, 48, 80]) await compare(n, 4, false);
for (const n of [12, 80]) await compare(n, 4, true);
await compare(80, 1, true);
await compare(80, 0, true);
for (const kind of ['page', 'count']) await compare(80, 4, true, kind);
for (const n of [12, 80]) {
  await compare(n, 4, false, 'hist', 'label');
  await compare(n, 4, true, 'hist', 'label');
  await compare(n, 1, false);
}
for (const positive of [0, 1]) await compare(12, 0, false, 'hist', 'app', positive);
