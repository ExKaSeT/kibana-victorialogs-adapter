// Run serially on an isolated candidate stack with the traffic override.
import assert from 'node:assert/strict';
import { defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const adapter = 'http://adapter:9200';
const logs = 'http://victorialogs:9428';
const traffic = process.env.COMPAT_VL_TRAFFIC_URL ?? 'http://vl-traffic:8080';
const index = 'compat-case-synthetic';
const long = 'sample '.repeat(128) + 'Sample';
const phrase = text => ({ match_phrase: { title: text } });
const match = (query, operator) => ({ match: { title: { query, operator } } });
const examples = [
  'Signal', 'signal', 'SIGNAL', 'sIgNaL', 'SignalBox', // 0..4
  'Белый', 'белый', 'БЕЛЫЙ', 'бЕлЫй',                 // 5..8
  'Red.Blue', 'RED.BLUE', 'red.blue', 'ReD.bLuE', 'Red Blue', 'Red', 'Blue', // 9..15
  long, long.toUpperCase(), long.replace('Sample', 'saMple'), // 16..18
];

// Fixed expectations for case-sensitive and original case-insensitive matching.
// Negative results must be the full complement, including the mixed spellings.
const checks = [
  ['word', match('Signal', 'or'), [0], [0, 1, 2, 3]],
  ['cyrillic', phrase('Белый'), [5], [5, 6, 7, 8]],
  ['punctuation', phrase('Red.Blue'), [9], [9, 10, 11, 12]],
  ['and', match('Red Blue', 'and'), [9, 13], [9, 10, 11, 12, 13]],
  ['or', match('Red Blue', 'or'), [9, 13, 14, 15], [9, 10, 11, 12, 13, 14, 15]],
  ['long', phrase(long), [16], [16, 17, 18]],
  ['exact', { match_phrase: { label: 'Signal' } }, [0]],
  ['prefix', { prefix: { label: 'Sign' } }, [0, 4]],
  ['wildcard', { wildcard: { label: 'Sign*' } }, [0, 4]],
  ['fieldless', { multi_match: { query: 'Signal' } }, [0]],
];
const simple = 'Morning birds above quiet silver water';
const capitals = 'Morning Birds Above Quiet Silver Water';
const count = 8192;
const scope = 'casecorrectness';
const perfScope = 'caseperformance';

async function native(query) {
  const started = performance.now();
  const response = await rawRequest(logs, '/select/logsql/query?' + new URLSearchParams({ query }));
  const ms = performance.now() - started;
  assert.ok(response.ok, 'Native query failed with HTTP ' + response.status);
  return { rows: response.text.trim().split('\n').filter(Boolean).map(JSON.parse), ms };
}

async function ingest(fixture, texts, offset) {
  const rows = texts.map((title, i) => ({
    _time: new Date(Date.UTC(2026, 1, 1) + (offset + i) * 1000).toISOString(),
    _id: String(offset + i), fixture, title, label: title, _msg: 'sample',
  }));
  const response = await rawRequest(logs, '/insert/jsonline?_stream_fields=fixture&_time_field=_time', {
    method: 'POST', headers: { 'content-type': 'application/x-ndjson' }, body: ndjson(rows),
  });
  assert.ok(response.ok, 'Ingest failed');
}

async function prepare() {
  const total = async name => Number((await native('fixture:=' + name + ' | stats count() as n')).rows[0].n);
  assert.equal(await total(scope) + await total(perfScope), 0, 'Use a fresh stack');
  await defineLogMappings(adapter, { index, baseFieldTypes: {
    '@timestamp': 'date', fixture: 'keyword', title: 'text', label: 'keyword',
  } });
  await ingest(scope, examples, 0);
  for (let i = 0; i < count; i += 1024) {
    await ingest(perfScope, Array.from({ length: 1024 }, (_, j) =>
      'row ' + (i + j) + ' ' + (j % 4 === 0 ? simple + ' ' + capitals : 'unrelated')), 1000 + i);
  }
  await waitUntil('synthetic samples', 25000, async () => {
    assert.equal(await total(scope), examples.length);
    assert.equal(await total(perfScope), count);
  });
}

async function search(fixture, condition, negative, size) {
  const bool = { filter: [{ term: { fixture } }] };
  if (negative) bool.must_not = [condition];
  else bool.filter.push(condition);
  const offset = (await trafficRequests(traffic)).length;
  const response = await rawRequest(adapter, '/' + index + '/_search', {
    method: 'POST', body: { size, track_total_hits: true, query: { bool } },
  });
  assert.ok(response.ok, 'Search failed with HTTP ' + response.status);
  const { hits } = JSON.parse(response.text);
  const reads = (await trafficRequests(traffic)).slice(offset).filter(r => r.path === '/select/logsql/query');
  const filter = reads.find(r => !r.query.includes(' | '))?.query;
  assert.ok(filter && reads.some(r => r.query === filter + ' | stats count() as count'));
  return { hits, filter };
}

function sorted(ids) {
  return ids.toSorted((a, b) => a - b);
}

const prior = filter => filter.replace(/"title":("(?:[^"\\]|\\.)*")/g, '"title":i($1)');
async function verify([name, condition, expected, original], negative) {
  const { hits, filter } = await search(scope, condition, negative, examples.length);
  const wanted = ids => negative ? examples.map((_, i) => i).filter(i => !ids.includes(i)) : ids;
  assert.deepEqual(sorted(hits.hits.map(hit => Number(hit._id))), wanted(expected), name);
  assert.equal(hits.total.value, wanted(expected).length, name);
  assert.equal(filter.includes('"title":"'), Boolean(original), name);
  const min = Date.UTC(2026, 1, 1);
  const response = await rawRequest(adapter, '/' + index + '/_search', {
    method: 'POST', body: {
      size: 0, track_total_hits: true,
      query: { bool: { filter: [{ term: { fixture: scope } }],
        [negative ? 'must_not' : 'must']: [condition] } },
      aggs: { timeline: { date_histogram: { field: '@timestamp', fixed_interval: '1s',
        min_doc_count: 0, extended_bounds: { min, max: min + examples.length * 1000 } } } },
    },
  });
  assert.equal(response.status, 200);
  const result = JSON.parse(response.text);
  assert.equal(result.hits.total.value, wanted(expected).length, name);
  assert.deepEqual(result.aggregations.timeline.buckets.map(b => [b.key, b.doc_count]),
    Array.from({ length: examples.length + 1 }, (_, i) =>
      [min + i * 1000, Number(wanted(expected).includes(i))]), name);
  if (original) {
    const { rows } = await native(prior(filter) + ' | fields _id');
    assert.deepEqual(sorted(rows.map(row => Number(row._id))), wanted(original), name + ' original');
  }
}

function summary(times) {
  times.sort((a, b) => a - b);
  return { medianMs: (times[9] + times[10]) / 2, p95Ms: times[18] };
}

async function measure(text, negative) {
  const { hits, filter } = await search(perfScope, phrase(text), negative, 1);
  const wanted = negative ? count * 3 / 4 : count / 4;
  assert.equal(hits.total.value, wanted);
  assert.ok(filter.includes('"title":"'));
  const tests = [prior(filter), filter];
  const samples = [[], []];
  for (let i = 0; i <= 20; i++) {
    for (const k of i % 2 ? [1, 0] : [0, 1]) {
      const { rows, ms } = await native(tests[k] + ' | stats count() as n');
      assert.equal(Number(rows[0].n), wanted);
      if (i) samples[k].push(ms);
    }
  }
  console.log(JSON.stringify({ capitals: text === capitals ? 6 : 1, negative,
    original: summary(samples[0]), sensitive: summary(samples[1]) }));
}

await prepare();
for (const check of checks) {
  await verify(check, false);
  await verify(check, true);
}
console.log('Verified positive and negative matches for ' + checks.length + ' cases');
for (const text of [simple, capitals]) {
  await measure(text, false);
  await measure(text, true);
}
