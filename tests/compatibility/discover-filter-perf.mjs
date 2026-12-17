// Run once on a disposable compatibility stack, isolated from other workloads.
import assert from 'node:assert/strict';
import { ndjson, rawRequest, waitUntil } from './fixture.mjs';

const base = 'http://victorialogs:9428';
const headers = { AccountID: '2357', ProjectID: '11' };
const streams = 96;
const rows = 60_000;

async function query(filter, limit) {
  const params = new URLSearchParams({ query: filter });
  if (limit) params.set('limit', String(limit));
  const start = performance.now();
  const response = await rawRequest(base, '/select/logsql/query?' + params, { headers });
  const duration = performance.now() - start;
  assert.ok(response.ok, 'LogsQL query failed');
  const data = response.text.trim().split('\n').filter(Boolean).map(JSON.parse);
  return { data, duration };
}

async function seed() {
  const count = async () => Number((await query('* | stats count() as n')).data[0].n);
  assert.equal(await count(), 0, 'Use a fresh disposable VictoriaLogs volume');
  for (let offset = 0; offset < rows; offset += 5000) {
    const batch = Array.from({ length: 5000 }, (_, j) => {
      const i = offset + j;
      return {
        _time: new Date(Date.UTC(2026, 1, 1) + i * 1000).toISOString(),
        app: 'a' + (i % streams),
        tag: i % 11 === 0 ? undefined : 'yes',
        marker: i % 11 === 0 ? 'yes' : undefined,
        _msg: (i % 7 === 0 ? 'Hello' : 'other') + ' sample ' + i + ' ' + 'word '.repeat(24),
      };
    });
    const result = await rawRequest(base, '/insert/jsonline?_stream_fields=app&_time_field=_time', {
      method: 'POST', headers, body: ndjson(batch),
    });
    assert.ok(result.ok);
  }
  await waitUntil('synthetic rows', 25000, async () => assert.equal(await count(), rows));
  // Separate ingestion and background flushes from the read-only benchmark.
  await new Promise(resolve => setTimeout(resolve, 10000));
  assert.equal(await count(), rows);
}

function summary(times) {
  times.sort((a, b) => a - b);
  return { medianMs: (times[9] + times[10]) / 2, p95Ms: times[18] };
}

async function compare(name, filters) {
  const result = { name };
  // Compare all matches outside the timed portion, independently of page size.
  const ids = async filter => (await query(filter + ' | fields _time')).data.map(row => row._time).sort();
  const control = await ids(filters[0]);
  assert.ok(control.length > 20);
  assert.deepEqual(await ids(filters[1]), control);
  for (const [kind, suffix] of Object.entries({
    total: ' | stats count() as n', histogram: ' | stats by (_time:1h) count() as n', page: '',
  })) {
    const samples = [[], []];
    let expected;
    for (let i = 0; i <= 20; i++) {
      for (const k of i % 2 ? [1, 0] : [0, 1]) {
        const { data, duration } = await query(filters[k] + suffix, kind === 'page' ? 20 : 0);
        const keys = data.map(row => [row._time, row.n]);
        if (kind === 'page') assert.deepEqual(data.map(row => row._time), control.slice(-20).reverse());
        else keys.sort();
        expected ??= keys;
        assert.deepEqual(keys, expected);
        if (i) samples[k].push(duration);
        else (result.cold ??= {})[kind] = [...(result.cold[kind] ?? []), duration];
      }
    }
    result[kind] = samples.map(summary);
  }
  result.rowsProcessed = [];
  for (const filter of filters) {
    const stats = await query(filter + ' | query_stats');
    result.rowsProcessed.push(stats.data[0].RowsProcessed);
  }
  console.log(JSON.stringify(result));
}

await seed();
const values = Array.from({ length: 80 }, (_, i) => JSON.stringify('a' + i));
const separate = values.map(v => 'NOT app:=' + v).join(' AND ');
const list = 'NOT app:in(' + values.join(',') + ')';
const selector = '{app not_in (' + values.join(',') + ')}';
const repetitions = process.argv.includes('--repeat') ? 3 : 1;
for (let run = 1; run <= repetitions; run++) {
  console.log('Round', run);
  await compare('order', ['_msg:i("Hello") AND marker:*', 'marker:* AND _msg:i("Hello")']);
  await compare('selective', ['_msg:"Hello" AND NOT tag:="yes"', 'NOT tag:="yes" AND _msg:"Hello"']);
  // Synthetic missing JSON column models the former presence check.
  const legacy = '(marker:* OR absent:json_array_contains_any("marker"))';
  await compare('exists', [legacy, 'marker:*']);
  await compare('missing', ['NOT ' + legacy, 'NOT marker:*']);
  await compare('control', ['*', '*']);
  await compare('case', ['_msg:i("Hello")', '_msg:"Hello"']);
  await compare('merge', [separate, list]);
  await compare('stream', [list, selector]);
  await compare('combined', [
    'NOT _msg:i("Hello") AND ' + separate + ' AND marker:*',
    selector + ' AND marker:* AND NOT _msg:"Hello"',
  ]);
}
