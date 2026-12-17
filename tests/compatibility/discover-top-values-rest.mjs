import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { defineLogMappings, rawRequest, request, seedVictoriaLogs, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const adapters = { baseline: 'http://adapter-baseline:9200', candidate: 'http://adapter:9200' };
const store = 'http://victorialogs:9428';
const traffic = process.env.COMPAT_VL_TRAFFIC_URL ?? 'http://vl-traffic:8080';
const index = 'compat-discover-top-values';
const tag = index;
const start = '2026-03-10T00:00:00.000Z';
const end = '2026-03-10T00:01:00.000Z';
const shardSize = 5000;
const totalRows = 16_384;
const field = 'sample_component';
const virtual = `${field}.keyword`;
const sampleSort = ` | sort by (_time desc, _stream_id, _msg, _id) limit ${shardSize}`;
const termOrder = Array.from({ length: 10 }, (_, n) => `low-${n}`);
const expected = {
  sample: {
    doc_count: 5000,
    sample_count: { value: 4971 },
    top_values: {
      doc_count_error_upper_bound: 0,
      sum_other_doc_count: 291,
      buckets: [
        { key: 'alpha', doc_count: 2000 }, { key: 'beta', doc_count: 1200 }, { key: 'gamma', doc_count: 801 },
        ...termOrder.slice(0, 7).map((key) => ({ key, doc_count: 97 })),
      ],
    },
  },
};
const body = {
  size: 0,
  track_total_hits: false,
  query: { bool: { filter: [{ term: { fixture: tag } }, { range: { '@timestamp': { gte: start, lt: end } } }] } },
  aggs: { sample: { sampler: { shard_size: shardSize }, aggs: {
    sample_count: { value_count: { field: virtual } },
    top_values: { terms: { field: virtual, size: 10 } },
  } } },
};

function fixtureEvents() {
  const recent = [
    ...Array(2000).fill('alpha'), ...Array(1200).fill('beta'), ...Array(800).fill('gamma'),
    ...termOrder.flatMap((key) => Array(97).fill(key)), ...Array(29).fill(undefined),
  ];
  const boundary = 20_000;
  const row = (n, offset, value) => ({
    event_id: `sample-${String(n).padStart(5, '0')}`,
    '@timestamp': new Date(Date.parse(start) + offset).toISOString(),
    fixture: tag,
    ...(value !== undefined && { [field]: value }),
  });
  return [
    ...recent.map((value, n) => row(n, boundary + n + 1, value)),
    // At the same timestamp and in the same stream, the earlier message wins.
    // Insert the losing row first so ingestion order cannot satisfy this check.
    row(shardSize, boundary, 'outside'), row(shardSize - 1, boundary, 'gamma'),
    ...Array.from({ length: totalRows - shardSize - 1 }, (_, n) => row(shardSize + 1 + n, n + 1, 'older')),
  ];
}

async function native(base, params, headers) {
  const result = await rawRequest(base, '/select/logsql/query?' + new URLSearchParams(params), { headers });
  assert.ok(result.ok, result.text);
  return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}

async function capture(lane) {
  const offset = (await trafficRequests(traffic, lane)).length;
  const started = performance.now();
  const { took: _took, ...response } = await request(adapters[lane], `/${index}/_search`, { method: 'POST', body });
  const adapterMs = performance.now() - started;
  const requests = (await trafficRequests(traffic, lane)).slice(offset).filter(({ path }) => path === '/select/logsql/query');
  return { adapterMs, requests, response };
}

function checkResponse({ response, requests }, lane) {
  assert.equal(response.timed_out, false);
  assert.equal(response._shards.failed, 0);
  assert.deepEqual(response.hits, {
    ...(lane === 'baseline' && { total: { value: 0, relation: 'eq' } }),
    max_score: 0, hits: [],
  });
  assert.deepEqual(response.aggregations, expected);
  assert.ok(requests.length, 'Expected captured VictoriaLogs traffic');
  for (const { query, status } of requests) {
    assert.equal(status, 200);
    assert.equal(query.split(sampleSort).length - 1, 1, query);
    assert.doesNotMatch(query, /\|\s*copy\b|sample_component\.keyword/);
  }
  assert.ok(requests.some(({ query }) => query.includes(`stats by (${field})`)), JSON.stringify(requests));
  assert.ok(requests.some(({ query }) => query.includes(`count(${field})`)), JSON.stringify(requests));
}

async function queryStats({ query, start, end, limit, accountID, projectID }) {
  const params = { query: query + ' | query_stats' };
  for (const [key, value] of Object.entries({ start, end, limit })) {
    if (value !== null && value !== undefined) params[key] = value;
  }
  const headers = {};
  if (accountID !== undefined) headers.AccountID = accountID;
  if (projectID !== undefined) headers.ProjectID = projectID;
  const [stats] = await native(traffic + '/native', params, headers);
  for (const name of ['RowsProcessed', 'BytesReadTotal', 'QueryDurationNsecs']) {
    assert.ok(Number.isFinite(Number(stats?.[name])), JSON.stringify(stats));
  }
  return stats;
}

const sum = (items, property) => items.reduce((total, item) => total + Number(item[property]), 0);
const median = (values) => values.toSorted((a, b) => a - b)[Math.floor(values.length / 2)];

async function measure(lanes, evidence) {
  for (let iteration = -1; iteration < 5; iteration++) {
    const order = iteration % 2 === 0 ? lanes : lanes.toReversed();
    for (const lane of order) {
      const sample = await capture(lane);
      const current = evidence[lane];
      current.capture ??= sample;
      checkResponse(sample, lane);
      assert.deepEqual(sample.requests.map(({ query }) => query), current.capture.requests.map(({ query }) => query));
      const stats = [];
      for (const entry of sample.requests) stats.push(await queryStats(entry));
      if (iteration >= 0) current.samples.push({
        stats,
        requests: sample.requests.length,
        adapterMs: sample.adapterMs,
        queryMs: sum(stats, 'QueryDurationNsecs') / 1e6,
        RowsProcessed: sum(stats, 'RowsProcessed'),
        BytesReadTotal: sum(stats, 'BytesReadTotal'),
      });
    }
  }
  for (const [lane, values] of Object.entries(evidence)) {
    values.median = Object.fromEntries(['requests', 'adapterMs', 'queryMs', 'RowsProcessed', 'BytesReadTotal']
      .map((metric) => [metric, median(values.samples.map((sample) => sample[metric]))]));
    console.log(lane, JSON.stringify(values.median));
  }
}

const baselineOnly = process.argv.includes('--baseline-only');
const candidateOnly = process.argv.includes('--candidate-only');
const lanes = baselineOnly ? ['baseline'] : candidateOnly ? ['candidate'] : ['baseline', 'candidate'];
const report = {
  revision: process.env.COMPAT_ADAPTER_REVISION,
  baseline: process.env.COMPAT_BASELINE_REVISION,
  project: process.env.COMPOSE_PROJECT,
  victoriaLogs: process.env.COMPAT_VICTORIALOGS_IMAGE,
  fixture: { totalRows, start, end }, body, expected,
  evidence: Object.fromEntries(lanes.map((lane) => [lane, { samples: [] }])),
};
const folder = join('/artifacts', new Date().toISOString().replaceAll(':', '-'));
try {
  await waitUntil('Top values REST services', 35_000, async () => {
    for (const lane of lanes) {
      assert.ok((await rawRequest(adapters[lane], '/')).ok, lane);
      await trafficRequests(traffic, lane);
    }
  });
  await seedVictoriaLogs(store, { tag, documentIDs: true, events: fixtureEvents() });
  await waitUntil('Top values fixture', 25_000, async () => {
    const [row] = await native(store, { query: `fixture:="${tag}" | stats count() as count`, start, end });
    assert.equal(Number(row?.count), totalRows);
  });
  for (const lane of lanes) {
    await defineLogMappings(adapters[lane], { index, baseFieldTypes: {
      '@timestamp': 'date', fixture: 'keyword',
      [field]: { type: 'text', fields: { keyword: { type: 'keyword' } } },
    } });
  }
  await measure(lanes, report.evidence);
  const { baseline, candidate } = report.evidence;
  if (baseline && candidate) {
    const { total: _total, ...baselineHits } = baseline.capture.response.hits;
    assert.deepEqual(candidate.capture.response, { ...baseline.capture.response, hits: baselineHits });
    assert.equal(baseline.capture.requests.length, 2, 'The baseline should reproduce duplicate sampling');
    report.delta = Object.fromEntries(Object.entries(candidate.median).map(([metric, value]) => [metric, value - baseline.median[metric]]));
  }
  const tested = (candidate ?? baseline).capture.requests;
  assert.equal(tested.length, 1, `Expected one VictoriaLogs query for Top values. Captured ${JSON.stringify(tested.map(({ query }) => query))}`);
  report.status = 'passed';
} catch (error) {
  report.status = 'failed';
  report.error = error.stack;
  console.error(error.stack);
  process.exitCode = 1;
} finally {
  await mkdir(folder, { recursive: true });
  const file = join(folder, 'discover-top-values-rest.json');
  await writeFile(file, JSON.stringify(report, null, 2) + '\n');
  console.log(file.replace('/artifacts', 'var/compatibility'));
}
