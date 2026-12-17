import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { performance } from 'node:perf_hooks';
import { rawRequest, waitUntil } from './fixture.mjs';
import { discoverPage, nativeQuery, ordinaryFixture, preparePageFixture, tiedFixture } from './discover-page-perf-fixture.mjs';
import { observeUnsupportedLogPage } from './rest-case.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const traffic = process.env.COMPAT_VL_TRAFFIC_URL ?? 'http://vl-traffic:8080';
const victorialogs = 'http://victorialogs:9428';
const adapters = { baseline: 'http://adapter-baseline:9200', candidate: 'http://adapter:9200' };
const baselineOnly = process.argv.includes('--baseline-only');
const direction = process.argv.includes('--old-new') ? 'asc' : 'desc';
const adapterLanes = baselineOnly ? ['baseline'] : ['baseline', 'candidate'];
const pageSize = 25;
const warmups = 1;
const repetitions = 3;
const maxPageRows = 2 * (pageSize + 1);
const exactCount = (record) => /\|\s*stats\s+count\(\)/i.test(record.query ?? '');
const seconds = Date.parse('2026-01-02T00:00:00Z');

async function search(lane, fixture, body, unsupported) {
  const result = await rawRequest(adapters[lane], `/${fixture.tag}/_search`, { method: 'POST', body });
  if (unsupported) return observeUnsupportedLogPage(result, unsupported);
  assert.ok(result.ok, `${lane} HTTP ${result.status}: ${result.text}`);
  const { hits, aggregations } = JSON.parse(result.text);
  return { hits: hits.hits.map(({ _id, sort }) => ({ id: _id, sort })), total: hits.total, aggregations };
}

async function measure(lane, action) {
  const before = (await trafficRequests(traffic, lane)).length;
  const started = performance.now();
  const response = await action();
  const elapsedMs = performance.now() - started;
  const requests = (await trafficRequests(traffic, lane)).slice(before);
  const queryRequests = requests.filter((record) => record.path === '/select/logsql/query');
  const logRequests = queryRequests.filter((record) => !/\|\s*stats\b/i.test(record.query ?? ''));
  const sum = (records, field) => records.reduce((n, record) => n + record[field], 0);
  return {
    response, elapsedMs, requests, logRequests,
    backendRequests: requests.length,
    backendRows: sum(queryRequests, 'rows'),
    backendBytes: sum(requests, 'bytes'),
    logRows: sum(logRequests, 'rows'),
  };
}

function assertBounded(sample, lane, fixture, step) {
  assert.ok(sample.logRequests.length > 0, `${lane} ${fixture.tag} ${step}: no instrumented log request`);
  assert.ok(sample.logRequests.some(hasLimit),
    `${lane} ${fixture.tag} ${step}: unbounded VictoriaLogs query with no limited page read: ${JSON.stringify(sample.logRequests)}`);
  assert.ok(sample.logRequests.every((record) => hasLimit(record) || isCursorTimestampRead(record, fixture.timeType)),
    `${lane} ${fixture.tag} ${step}: unbounded VictoriaLogs query: ${JSON.stringify(sample.logRequests)}`);
  assert.ok(sample.logRows <= maxPageRows,
    `${lane} ${fixture.tag} ${step}: read ${sample.logRows} rows for a ${pageSize}-row page (bound ${maxPageRows})`);
}

function hasLimit({ query, limit }) {
  return Number(limit) > 0 || /(?:\blimit\s+\d+|\|\s*(?:first|last)\s+\d+)/i.test(query ?? '');
}

function nanoseconds(value) {
  const parsed = value?.match(/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)$/);
  if (!parsed) return null;
  const [, whole, fractions = '', zone] = parsed;
  const millis = Date.parse(whole + zone);
  if (!Number.isFinite(millis)) return null;
  return BigInt(millis) * 1_000_000n + BigInt(fractions.padEnd(9, '0'));
}

function isCursorTimestampRead({ start, end }, timeType) {
  const lower = nanoseconds(start);
  const upper = nanoseconds(end);
  if (lower === null || upper === null) return false;
  const width = upper - lower;
  return width > 0 && width <= (timeType === 'date_nanos' ? 1n : 1_000_000n);
}

function expectedPage(fixture, step) {
  const offset = step === 'next' ? pageSize : 0;
  const ordered = direction === 'asc' ? fixture.events : fixture.events.toReversed();
  return ordered.slice(offset, offset + pageSize);
}

function assertUntrackedTotal(response, lane) {
  assert.deepEqual(response.total, lane === 'baseline' ? { value: response.hits.length, relation: 'eq' } : undefined);
}

function comparableResponse(response) {
  const { total: _total, ...rest } = response;
  return rest;
}

function assertPage(response, expected, lane) {
  assert.deepEqual(response.hits.map(({ id }) => id), expected.map(({ _id }) => _id));
  assert.deepEqual(response.hits.map(({ sort }) => sort?.[0]), expected.map(({ _time }) => _time));
  assert.ok(response.hits.every(({ sort }) => Number.isSafeInteger(sort?.[1])));
  assertUntrackedTotal(response, lane);
}

function nativePage(fixture, cursor) {
  const filter = `fixture:=${JSON.stringify(fixture.tag)} selected:="keep"`;
  const window = { start: fixture.start, end: fixture.endExclusive };
  if (cursor && direction === 'asc') window.start = new Date(Date.parse(cursor) + 1).toISOString();
  if (cursor && direction === 'desc') window.end = cursor;
  return nativeQuery(`${traffic}/native`, `${filter} | sort by (_time ${direction}) limit ${pageSize}`, window);
}

function pageRequest(fixture, size, overrides) {
  const request = discoverPage(fixture, size, overrides);
  request.sort[0]['@timestamp'].order = direction;
  request.sort[1]._doc.order = direction;
  return request;
}

async function samplePages(fixture, report) {
  const samples = { first: {}, next: {} };
  report[fixture.tag] = { matches: fixture.events.length, samples };
  for (const step of Object.keys(samples)) {
    for (const lane of [...adapterLanes, 'native']) samples[step][lane] = [];
  }
  for (let iteration = -warmups; iteration < repetitions; iteration++) {
    // Alternate execution order to avoid giving every warmed cache to one adapter.
    const lanes = iteration % 2 === 0 ? adapterLanes : adapterLanes.toReversed();
    for (const lane of lanes) {
      const request = pageRequest(fixture, pageSize);
      const first = await measure(lane, () => search(lane, fixture, request));
      const cursor = first.response.hits.at(-1)?.sort;
      assert.ok(cursor, `${lane} cannot paginate ${fixture.tag} without a cursor`);
      const next = await measure(lane, () => search(lane, fixture, { ...request, search_after: cursor }));
      if (iteration >= 0) {
        samples.first[lane].push(first);
        samples.next[lane].push(next);
      }
    }
    const first = await measure('native', () => nativePage(fixture));
    const next = await measure('native', () => nativePage(fixture, first.response.at(-1)?._time));
    if (iteration >= 0) {
      // The exact native rows are reproducible from the query and known fixture. Keep compact reports.
      for (const sample of [first, next]) sample.response = sample.response.map(({ _id, _time }) => ({ id: _id, time: _time }));
      samples.first.native.push(first);
      samples.next.native.push(next);
    }
  }
}

function verifyPerformance(fixtures, report) {
  for (const fixture of fixtures) {
    for (const [step, lanes] of Object.entries(report[fixture.tag].samples)) {
      const expected = expectedPage(fixture, step);
      for (const baseline of lanes.baseline) {
        assertPage(baseline.response, expected, 'baseline');
        assert.equal(baseline.logRows, fixture.events.length, `baseline ${fixture.tag} ${step} full-window rows`);
      }
      for (const native of lanes.native) {
        assert.deepEqual(native.response.map(({ id }) => id), expected.map(({ _id }) => _id));
        assert.equal(native.logRows, pageSize);
      }
      const checkedLane = baselineOnly ? 'baseline' : 'candidate';
      for (const sample of lanes[checkedLane]) {
        assertPage(sample.response, expected, checkedLane);
        assert.deepEqual(comparableResponse(sample.response), comparableResponse(lanes.baseline[0].response), `${fixture.tag} ${step} old-path contract`);
        assert.ok(!sample.requests.some(exactCount), `${fixture.tag} ${step} requested an exact total`);
        assertBounded(sample, checkedLane, fixture, step);
      }
    }
  }
  for (const step of ['first', 'next']) {
    const observed = (fixture) => Math.max(...report[fixture.tag].samples[step].candidate.map(({ logRows }) => logRows));
    assert.ok(observed(fixtures[1]) <= observed(fixtures[0]) + pageSize + 1, `${step} backend rows scale with window matches`);
  }
}

async function walkPages(lane, fixture) {
  const samples = [];
  const request = pageRequest(fixture, 4);
  let after;
  for (let i = 0; i <= Math.ceil(fixture.events.length / request.size); i++) {
    const sample = await measure(lane, () => search(lane, fixture, { ...request, search_after: after }));
    samples.push({ after, ...sample });
    const { hits } = sample.response;
    assertUntrackedTotal(sample.response, lane);
    assert.ok(!sample.requests.some(exactCount), `${lane} tie page exact count`);
    if (!hits.length) break;
    after = hits.at(-1).sort;
  }
  assert.deepEqual(samples.at(-1).response.hits, [], `${lane} exhausted cursor`);
  const hits = samples.flatMap((sample) => sample.response.hits);
  const sortedEvents = fixture.events.toSorted((a, b) =>
    direction === 'asc' ? a._time.localeCompare(b._time) : b._time.localeCompare(a._time));
  assert.deepEqual(hits.map(({ sort }) => sort[0]), sortedEvents.map(({ _time }) => _time), `${lane} nanosecond order and boundaries`);
  assert.deepEqual(hits.map(({ id }) => id).sort(), sortedEvents.map(({ _id }) => _id).sort(), `${lane} complete fixture without duplicates`);
  return samples;
}

async function verifyContracts(ties, ordinary, report) {
  const unsupported = { offset: /\bfrom\b/, collapse: /Collapse by "group"/ };
  const expectedHistogram = new Map();
  for (const event of ordinary.events) {
    const key = seconds + Math.floor((Date.parse(event._time) - seconds) / 10_000) * 10_000;
    expectedHistogram.set(key, (expectedHistogram.get(key) ?? 0) + 1);
  }
  for (const lane of adapterLanes) {
    const evidence = report[lane] = { ties: await walkPages(lane, ties) };
    const ascending = discoverPage(ties, 4);
    ascending.sort[0]['@timestamp'].order = 'asc';
    const hist = { aggs: { time: { date_histogram: { field: '@timestamp', fixed_interval: '10s', min_doc_count: 1 } } } };
    const cases = {
      ascending,
      offset: { ...ascending, from: 3 },
      collapse: { ...ascending, collapse: { field: 'group' } },
      count: discoverPage(ordinary, 0, { track_total_hits: true }),
      noCount: discoverPage(ordinary, 0),
      countPage: pageRequest(ordinary, pageSize, { track_total_hits: true }),
      histogram: pageRequest(ordinary, 4, { ...hist, track_total_hits: true }),
    };
    for (const [name, request] of Object.entries(cases)) {
      const fixture = ['count', 'noCount', 'countPage', 'histogram'].includes(name) ? ordinary : ties;
      const reason = lane === 'candidate' ? unsupported[name] : undefined;
      evidence[name] = await measure(lane, () => search(lane, fixture, request, reason));
      if (reason) assert.ok(evidence[name].requests.every(({ path }) => path !== '/select/logsql/query'), name);
    }
    const after = evidence.countPage.response.hits.at(-1)?.sort;
    assert.ok(after, `${lane} exact-total page has no cursor`);
    evidence.countAfter = await measure(lane, () => search(lane, ordinary, { ...cases.countPage, search_after: after }));
    const total = { value: ordinary.events.length, relation: 'eq' };
    for (const name of ['count', 'countPage', 'countAfter', 'histogram']) {
      assert.deepEqual(evidence[name].response.total, total, `${lane} ${name} exact total`);
    }
    if (lane === 'candidate') {
      for (const name of ['countPage', 'countAfter']) {
        assertBounded(evidence[name], lane, ordinary, name);
        assert.ok(evidence[name].requests.some(exactCount), `${lane} ${name} exact total uses stats count`);
      }
    }
    for (const name of ['count', 'noCount']) assert.deepEqual(evidence[name].logRequests, [], `${lane} size:0 hit reads`);
    assert.ok(evidence.count.requests.some(exactCount), `${lane} size:0 exact total uses stats count`);
    assert.ok(!evidence.noCount.requests.some(exactCount), `${lane} size:0 without exact total`);
    for (const name of ['ascending', 'noCount']) assertUntrackedTotal(evidence[name].response, lane);
    const buckets = evidence.histogram.response.aggregations.time.buckets;
    assert.deepEqual(buckets.map(({ key, doc_count }) => [key, doc_count]), [...expectedHistogram]);
  }
  if (!baselineOnly) {
    for (const name of ['count', 'countPage', 'countAfter', 'histogram']) {
      assert.deepEqual(report.candidate[name].response, report.baseline[name].response, `${name} contract`);
    }
    for (const name of ['ascending', 'noCount']) {
      assert.deepEqual(comparableResponse(report.candidate[name].response), comparableResponse(report.baseline[name].response), `${name} contract`);
    }
    assert.deepEqual(report.candidate.ties.map(({ after, response }) => ({ after, response: comparableResponse(response) })),
      report.baseline.ties.map(({ after, response }) => ({ after, response: comparableResponse(response) })), 'tie pages compared with old adapter');
  }
}

function summarize(report) {
  for (const { samples, matches } of Object.values(report)) {
    for (const [step, lanes] of Object.entries(samples)) {
      for (const [lane, values] of Object.entries(lanes)) {
        const summary = values.map(({ backendRequests, backendRows, backendBytes, elapsedMs }) =>
          [backendRequests, backendRows, backendBytes, Number(elapsedMs.toFixed(2))]);
        console.log(`${matches} matches ${step} ${lane}: ${JSON.stringify(summary)} [requests, rows, bytes, ms]`);
      }
    }
  }
}

const folder = join('/artifacts', new Date().toISOString().replaceAll(':', '-'));
const report = {
  variant: 'adapter-specific',
  scope: 'Discover timestamp first page and search_after',
  revision: process.env.COMPAT_ADAPTER_REVISION ?? null,
  baseline: process.env.COMPAT_BASELINE_REVISION ?? 'd1eb12a',
  baselineImage: process.env.COMPAT_BASELINE_IMAGE ?? 'kvl-adapter-baseline:d1eb12a',
  victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE ?? null,
  baselineOnly, direction, pageSize, maxPageRows, warmups, repetitions,
  conditions: 'One warm-up first/next pair per lane and fixture. Three serial measured pairs, alternating adapter order. Same VictoriaLogs store and fixture, no forced cold cache. Backend response sizes count identity-encoded bytes. Native baseline uses the same filter/time window and native timestamp sort/limit.',
  performance: {}, contracts: {},
};
try {
  await waitUntil('performance services', 35_000, async () => {
    for (const lane of adapterLanes) {
      const result = await rawRequest(adapters[lane], '/');
      assert.ok(result.ok, `${lane} HTTP ${result.status}`);
    }
    await trafficRequests(traffic);
  });
  const fixtures = [ordinaryFixture('perf_small', 2_000), ordinaryFixture('perf_large', 24_000)];
  const ties = tiedFixture();
  for (const fixture of [...fixtures, ties]) {
    await preparePageFixture(victorialogs, adapterLanes.map((lane) => adapters[lane]), fixture);
  }
  for (const fixture of fixtures) await samplePages(fixture, report.performance);
  summarize(report.performance);
  // The baseline-only replay serves as a falsifying control for the same row gate.
  verifyPerformance(fixtures, report.performance);
  await verifyContracts(ties, fixtures[0], report.contracts);
  report.status = 'passed';
} catch (error) {
  report.status = 'failed';
  report.error = error.stack;
  console.error(error.stack);
  process.exitCode = 1;
} finally {
  await mkdir(folder, { recursive: true });
  const file = join(folder, 'discover-page-performance.json');
  await writeFile(file, JSON.stringify(report, null, 2) + '\n');
  console.log(file.replace('/artifacts', 'var/compatibility'));
}
