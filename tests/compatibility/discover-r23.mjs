// R23 diagnostic only. Compare document multiplicities on an isolated, stable dataset.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { writeFile } from 'node:fs/promises';
import { setTimeout as delay } from 'node:timers/promises';
import { ndjson, rawRequest, waitUntil } from './fixture.mjs';

const vl = 'http://victorialogs:9428';
const adapter = 'http://adapter:9200';
const index = 'logs';
const epoch = Date.UTC(2026, 1, 20);
const sizes = [1, 2, 3, 5, 8, 9];
const iso = ms => new Date(ms).toISOString();
const projection = '_time,_msg,_id,r23_case,sample_variant,amb_a,amb_b,amb_c,amb_d';

// Every fixture value is a nonempty string. Different partitions of this string
// into fields have the same serialization in formatter.generateID.
function ambiguousFields(mask) {
  const keys = ['amb_a', 'amb_b', 'amb_c', 'amb_d'];
  const values = ['p', 'q', 'r', 's'];
  const fields = { [keys[0]]: values[0] };
  let current = keys[0];
  for (let i = 1; i < keys.length; i++) {
    if (mask & (1 << (i - 1))) {
      current = keys[i];
      fields[current] = values[i];
    } else {
      fields[current] += `|${keys[i]}:${values[i]}`;
    }
  }
  return fields;
}

function fixture(name, ordinal) {
  const start = epoch + ordinal * 3600000;
  const row = (seconds, fields = {}) => ({
    _time: iso(start + seconds * 1000), _msg: 'synthetic r23', r23_case: name, ...fields,
  });
  const guard = seconds => row(seconds, { _id: `r23-${name}-edge-${seconds}` });
  if (name === 'A-minimal') {
    return { name, start: iso(start), end: iso(start + 60000), rows: [row(2), row(2)] };
  }
  const group = Array.from({ length: 6 }, (_, i) => {
    switch (name) {
      case 'A': return row(2);
      case 'B': return row(2, { _id: 'r23-B-repeated', sample_variant: String(i) });
      case 'C': return row(2, ambiguousFields(i));
      case 'D': return row(2 + i, { _id: 'r23-D-repeated' });
      case 'E': return row(2, { _id: `r23-E-unique-${i}` });
      default: throw Error(name);
    }
  });
  return { name, start: iso(start), end: iso(start + 60000), rows: [guard(0), guard(1), ...group, guard(8), guard(9)] };
}

const canonical = value => JSON.stringify(value, (key, v) =>
  v && typeof v === 'object' && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => a.localeCompare(b))) : v);

function multiset(rows) {
  const counts = new Map();
  for (const row of rows) {
    const key = canonical(row);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return [...counts].sort(([a], [b]) => a.localeCompare(b));
}

function differences(expected, actual) {
  const delta = new Map(multiset(expected));
  for (const [key, count] of multiset(actual)) delta.set(key, (delta.get(key) ?? 0) - count);
  const missing = [], repeated = [];
  for (const [key, count] of delta) {
    if (count > 0) missing.push({ document: JSON.parse(key), count });
    if (count < 0) repeated.push({ document: JSON.parse(key), count: -count });
  }
  return { missing, repeated, missingCount: missing.reduce((n, r) => n + r.count, 0), repeatedCount: repeated.reduce((n, r) => n + r.count, 0) };
}

function ingestionView(row) {
  const { _stream, _stream_id, ...fields } = row;
  return Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== '').map(([key, value]) =>
    [key, key === '_time' ? iso(Date.parse(value)) : value]));
}

function identity(row) {
  return row._id || createHash('sha256').update(Object.keys(row).sort().map(key => `${key}:${row[key]}|`).join('')).digest('hex').slice(0, 16);
}

function docKey(id) {
  let hash = 14695981039346656037n;
  for (const byte of Buffer.from(index + '\0' + id)) hash = BigInt.asUintN(64, (hash ^ BigInt(byte)) * 1099511628211n);
  return Number(hash & ((1n << 53n) - 1n));
}

function expectedHit(row) {
  const id = identity(row);
  const { _id, _time, ...source } = row;
  return { id, sort: [Date.parse(_time), docKey(id)], source: { ...source, '@timestamp': _time } };
}

async function native(s, query = '*') {
  const params = new URLSearchParams({ query, start: s.start, end: s.end });
  const response = await rawRequest(vl, '/select/logsql/query?' + params);
  assert.ok(response.ok, `VictoriaLogs status ${response.status}: ${response.text}`);
  return response.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}

async function confirmVisibility(s, ack) {
  const expected = multiset(s.rows.map(ingestionView));
  let previous, streak = 0, attempts = 0;
  const deadline = performance.now() + 30000;
  while (performance.now() < deadline) {
    attempts++;
    const rows = await native(s);
    const projected = await native(s, `* | fields ${projection}`);
    const stream = await native(s, `{r23_case=${JSON.stringify(s.name)}}`);
    const count = await native(s, '* | stats count() as count');
    const full = multiset(rows);
    const visible = canonical(multiset(rows.map(ingestionView))) === canonical(expected) &&
      canonical(multiset(projected.map(ingestionView))) === canonical(expected) &&
      canonical(multiset(stream)) === canonical(full) && Number(count[0]?.count) === s.rows.length &&
      rows.every(row => row._stream);
    streak = visible ? (canonical(previous) === canonical(full) ? streak + 1 : 1) : 0;
    previous = full;
    if (streak === 3) return { rows, attempts, ms: Math.round(performance.now() - ack), consecutive: streak };
    await delay(100);
  }
  throw Error(`Visibility timeout for ${s.name}, attempts=${attempts}, last raw multiset=${canonical(previous)}`);
}

function compareKeys(a, b, direction) {
  return (direction === 'asc' ? 1 : -1) * (a[0] - b[0] || a[1] - b[1]);
}

async function search(s, direction, size, cursor) {
  const body = {
    size, track_total_hits: true,
    query: { range: { '@timestamp': { gte: s.start, lt: s.end } } },
    sort: [{ '@timestamp': direction }, { _doc: direction }],
    ...(cursor && { search_after: cursor }),
  };
  const response = await rawRequest(adapter, `/${index}/_search`, { method: 'POST', body });
  assert.ok(response.ok, `Adapter status ${response.status}: ${response.text}`);
  const data = JSON.parse(response.text);
  assert.deepEqual(data.hits.total, { value: s.rows.length, relation: 'eq' });
  return { total: data.hits.total.value, hits: data.hits.hits.map(hit => ({ id: hit._id, sort: hit.sort, source: hit._source })) };
}

async function assertStable(s, raw) {
  assert.deepEqual(multiset(await native(s)), multiset(raw), `${s.name}: raw visibility changed during pagination`);
}

async function walk(s, raw, full, direction, size) {
  let cursor, repeatedCursor = false, terminated = false;
  const cursors = new Set(), pages = [], seen = [];
  for (let i = 0; i <= full.length + 1; i++) {
    await assertStable(s, raw);
    const result = await search(s, direction, size, cursor);
    await assertStable(s, raw);
    const expectedKeys = full.filter(hit => !cursor || compareKeys(hit.sort, cursor, direction) > 0).slice(0, size).map(hit => hit.sort);
    const keyOrderMatches = canonical(result.hits.map(hit => hit.sort)) === canonical(expectedKeys);
    seen.push(...result.hits);
    const next = result.hits.at(-1)?.sort;
    const equalKeySize = next ? full.filter(hit => compareKeys(hit.sort, next, direction) === 0).length : 0;
    const returnedWithKey = next ? seen.filter(hit => compareKeys(hit.sort, next, direction) === 0).length : 0;
    pages.push({ cursorIn: cursor ?? null, cursorOut: next ?? null, total: result.total, hits: result.hits,
      keyOrderMatches, equalKeySize, returnedWithKey });
    if (!next) { terminated = true; break; }
    if (cursors.has(canonical(next))) { repeatedCursor = true; break; }
    cursors.add(canonical(next));
    cursor = next;
  }
  const delta = differences(full, seen);
  return { direction, size, loaded: s.rows.length, direct: raw.length, total: full.length, received: seen.length,
    ...delta, terminated, prematureEmpty: terminated && delta.missingCount > 0,
    repeatedCursor, keyOrderMatches: pages.every(page => page.keyOrderMatches), pages };
}

const fixtures = ['A', 'B', 'C', 'D', 'E', 'A-minimal'].map(fixture);
const scenarios = process.argv.includes('--minimal') ? fixtures.filter(s => s.name === 'A-minimal') : fixtures;
const report = { revision: process.env.COMPAT_ADAPTER_REVISION || null, images: {
  victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE, adapterESVersion: '8.19.25',
}, cases: [] };
const artifact = `/artifacts/r23-${Date.now()}.json`;

// Refuse any populated backend. All ingestion is completed before visibility
// checks and all subsequent requests are reads (there is no concurrent writer).
const empty = await waitUntil('VictoriaLogs ready', 30000, async () => {
  const response = await rawRequest(vl, '/select/logsql/query?query=*');
  assert.ok(response.ok);
  return response;
});
assert.equal(empty.text.trim(), '', 'R23 requires a fresh disposable VictoriaLogs');
const ingestion = await rawRequest(vl, '/insert/jsonline?_stream_fields=r23_case&_time_field=_time', {
  method: 'POST', body: ndjson(scenarios.flatMap(s => s.rows)), headers: { 'content-type': 'application/x-ndjson' },
});
assert.ok(ingestion.ok, ingestion.text);
const ack = performance.now();

for (const s of scenarios) {
  const visibility = await confirmVisibility(s, ack);
  const raw = visibility.rows;
  const entry = { case: s.name, loaded: s.rows.length, direct: raw.length, visibility: {
    attempts: visibility.attempts, ms: visibility.ms, consecutive: visibility.consecutive,
  }, insertedRows: s.rows, directRows: raw, orders: [] };
  report.cases.push(entry);
  for (const direction of ['asc', 'desc']) {
    const result = await search(s, direction, s.rows.length + 1);
    await assertStable(s, raw);
    const expected = raw.map(expectedHit);
    assert.deepEqual(multiset(result.hits), multiset(expected), `${s.name} ${direction}: full result differs from raw rows`);
    const expectedKeys = expected.map(hit => hit.sort).sort((a, b) => compareKeys(a, b, direction));
    assert.deepEqual(result.hits.map(hit => hit.sort), expectedKeys, 'full sort keys');
    const order = { direction, total: result.total, fullHits: result.hits, walks: [] };
    entry.orders.push(order);
    for (const size of s.name === 'A-minimal' ? [1] : sizes) {
      const observed = await walk(s, raw, result.hits, direction, size);
      order.walks.push(observed);
      console.log(JSON.stringify({ case: s.name, direction, size, loaded: observed.loaded, direct: observed.direct,
        total: observed.total, received: observed.received, missing: observed.missingCount, repeated: observed.repeatedCount,
        terminated: observed.terminated, prematureEmpty: observed.prematureEmpty, repeatedCursor: observed.repeatedCursor,
        keyOrderMatches: observed.keyOrderMatches }));
    }
  }
  await writeFile(artifact, JSON.stringify(report, null, 2));
}
console.log(`R23 evidence: ${artifact}`);
