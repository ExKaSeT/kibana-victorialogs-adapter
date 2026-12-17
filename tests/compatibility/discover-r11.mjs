import assert from 'node:assert/strict';
import { appendFileSync, writeFileSync, readFileSync } from 'node:fs';
import { chromium } from 'playwright';
import { defineLogMappings, ndjson, request, waitUntil } from './fixture.mjs';
import { discoverURL, readResults } from './discover.mjs';

const vl = 'http://victorialogs:9428', adapter = 'http://adapter:9200';
const kibana = 'http://kibana-candidate:5601', fault = 'http://fault:8080';
const index = 'r11-synthetic', dataViewID = 'r11-synthetic';
const start = Date.UTC(2026, 1, 1), end = start + 3600000;
const words = 'abcdefghijkl';
const patternCount = Number(process.env.R11_PATTERNS ?? 48);
const patterns = Array.from({ length: patternCount }, (_, i) =>
  '*a*b*c*d*' + words[i % 12] + '*' + words[Math.floor(i / 12)] + '*e');
const heavyKql = 'tag: "r11-heavy" and ' + patterns.map(p => 'not payload: ' + p).join(' and ');
const lightKql = 'tag: "r11-light"';
const time = { start: new Date(start).toISOString(), end: new Date(end).toISOString() };
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const stamp = Date.now();
const output = '/artifacts/r11-' + stamp + '.jsonl';
const datasetPath = '/artifacts/r11-dataset.json';
const save = data => appendFileSync(output, JSON.stringify(data) + '\n');

async function fetchText(url, options = {}, timeout = 40000) {
  const response = await fetch(url, { signal: AbortSignal.timeout(timeout), ...options });
  return { status: response.status, text: await response.text() };
}
async function control(mode = '') {
  return JSON.parse((await fetchText(fault + '/_r11?mode=' + mode)).text);
}
async function native(query) {
  const result = await fetchText(vl + '/select/logsql/query?' + new URLSearchParams({ query }));
  assert.equal(result.status, 200, result.text);
  return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
}
const count = async tag => Number((await native('tag:=' + JSON.stringify(tag) + ' | stats count() as n'))[0]?.n ?? 0);

async function sample() {
  const before = Date.now();
  const result = await fetchText(vl + '/metrics', {}, 3000);
  assert.equal(result.status, 200);
  const lines = result.text.split('\n').filter(l =>
    /^(process_cpu_seconds_total|process_cpu_seconds_user_total|process_cpu_seconds_system_total|process_resident_memory_bytes|go_memstats_heap_alloc_bytes|vl_concurrent_select_|vl_http_requests_total\{path="\/select\/logsql\/query"|vl_http_request_duration_seconds_(count|sum)\{path="\/select\/logsql\/query"|vl_slow_queries_total|vl_storage_pending_rows)/.test(l));
  const values = {};
  for (const line of lines) {
    const m = /^(\S+)\s+(\S+)$/.exec(line);
    if (m) values[m[1]] = Number(m[2]);
  }
  return { before, at: Date.now(), values };
}
const active = s => s.values.vl_concurrent_select_current;
async function sampleFor(ms) {
  const samples = [], until = Date.now() + ms;
  do { samples.push(await sample()); await delay(100); } while (Date.now() < until);
  return samples;
}
async function profile(label) {
  const before = Date.now();
  const response = await fetchText(vl + '/debug/pprof/goroutine?debug=2', {}, 3000);
  const file = '/artifacts/r11-' + stamp + '-' + label + '-goroutines.txt';
  writeFileSync(file, response.text);
  return { before, at: Date.now(), status: response.status, file,
    searchStacks: response.text.split('\n').filter(l => /logstorage.*(blockSearch|filterRegexp|searchParallel|pipeStats|runPipes)|regexp.*(doExecute|tryBacktrack|match)/.test(l)).slice(0, 100) };
}
function startMonitor(samples) {
  let stopped = false;
  const done = (async () => {
    while (!stopped) {
      try { samples.push(await sample()); }
      catch (error) { samples.push({ at: Date.now(), error: error.message }); }
      await delay(100);
    }
  })();
  return async () => { stopped = true; await done; };
}
async function poll(label, predicate, timeout = 20000, interval = 100) {
  const until = Date.now() + timeout;
  do {
    const value = await predicate();
    if (value) return value;
    await delay(interval);
  } while (Date.now() < until);
  throw new Error('timeout waiting for ' + label);
}
async function idle() {
  await poll('VL idle', async () => active(await sample()) === 0, 35000);
}

function body() {
  return { size: 0, track_total_hits: true, query: { bool: {
    filter: [{ match_phrase: { tag: 'r11-heavy' } }, { range: { '@timestamp': { gte: time.start, lte: time.end } } }],
    must_not: patterns.map(value => ({ wildcard: { payload: value } })),
  } }, aggs: { timeline: { date_histogram: { field: '@timestamp', fixed_interval: '1h', min_doc_count: 1 } } } };
}

async function ingest(from, to) {
  const payload = 'abcdefghijklmnopqrstuvwxyz0123456789'.repeat(114);
  for (let offset = from; offset < to; offset += 200) {
    const rows = Array.from({ length: Math.min(200, to - offset) }, (_, j) => {
      const i = offset + j;
      return { _time: new Date(start + i).toISOString(), _id: 'h' + i, event_id: 'h' + i,
        tag: 'r11-heavy', payload: payload + i + 'Z', _msg: 'synthetic heavy' };
    });
    const result = await fetchText(vl + '/insert/jsonline?_stream_fields=tag&_time_field=_time',
      { method: 'POST', body: ndjson(rows) });
    assert.equal(result.status, 200, result.text);
  }
  await waitUntil('loaded rows', 30000, async () => assert.equal(await count('r11-heavy'), to));
}
async function calibrate() {
  const metricResponse = await fetchText(vl + '/metrics');
  writeFileSync('/artifacts/r11-' + stamp + '-metrics.txt', metricResponse.text);
  const endpoint = await fetchText(vl + '/api/v1/status/active_queries');
  save({ kind: 'capabilities', activeQueries: endpoint.status, metrics: await sample() });
  assert.equal(await count('r11-heavy'), 0, 'use a fresh backend');
  await defineLogMappings(adapter, { index, baseFieldTypes: {
    '@timestamp': 'date', tag: 'keyword', payload: 'keyword', event_id: 'keyword',
  } });
  const light = Array.from({ length: 5 }, (_, i) => ({ _time: new Date(start + 1800000 + i).toISOString(),
    _id: 'l' + i, event_id: 'l' + i, tag: 'r11-light', payload: 'light', _msg: 'synthetic light' }));
  assert.equal((await fetchText(vl + '/insert/jsonline?_stream_fields=tag&_time_field=_time',
    { method: 'POST', body: ndjson(light) })).status, 200);
  let rows = 0, chosen;
  for (const target of [500, 1500, 4000, 10000, 20000, 40000]) {
    await ingest(rows, target);
    rows = target;
    await delay(3000);
    await idle();
    const samples = await sampleFor(1000);
    const stop = startMonitor(samples);
    const pre = await control('control');
    const t = Date.now();
    const result = await fetchText(adapter + '/' + index + '/_async_search', {
      method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body()),
    });
    const elapsed = Date.now() - t;
    await idle();
    await delay(700);
    await stop();
    const steps = (await control()).steps.slice(pre.steps.length);
    save({ kind: 'calibration', rows, elapsed, status: result.status, samples, steps, response: result.text.slice(0, 2000) });
    console.log('calibration', rows, elapsed, result.status, 'metrics', samples.at(-1)?.values);
    if (result.status !== 200) throw new Error('calibration exceeded cap: ' + result.text);
    assert.equal(JSON.parse(result.text).response.hits.total.value, rows);
    if (elapsed >= 6500) { chosen = { rows, elapsed }; break; }
  }
  assert.ok(chosen, 'could not generate query longer than 6.5s within data cap');
  writeFileSync(datasetPath, JSON.stringify({ ...chosen, time, patterns, heavyKql, index }));
  console.log('selected', chosen, output);
}

async function tune() {
  const rows = await count('r11-heavy');
  assert.ok(rows > 0);
  await idle();
  const pre = await control('control');
  const samples = await sampleFor(1000);
  const stop = startMonitor(samples);
  const t = Date.now();
  const result = await fetchText(adapter + '/' + index + '/_async_search', {
    method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body()),
  });
  const elapsed = Date.now() - t;
  await idle();
  await delay(700);
  await stop();
  const steps = (await control()).steps.slice(pre.steps.length);
  save({ kind: 'tune', rows, patternCount, elapsed, status: result.status, samples, steps, response: result.text });
  assert.equal(result.status, 200, result.text);
  assert.equal(JSON.parse(result.text).response.hits.total.value, rows);
  assert.ok(elapsed >= 4500 && elapsed < 18000, 'tuned workload duration');
  writeFileSync(datasetPath, JSON.stringify({ rows, elapsed, time, patterns, heavyKql, index }));
  console.log('tuned', rows, patternCount, elapsed, output);
}

if (process.argv.includes('--calibrate')) await calibrate();
else if (process.argv.includes('--tune')) await tune();
else if (process.argv.includes('--probe')) {
  console.log(await sample());
  const r = await profile('probe');
  console.log(r);
} else {
  const data = JSON.parse(readFileSync(datasetPath, 'utf8'));
  await runUI(data);
}

async function runUI(data) {
  assert.equal(await count('r11-heavy'), data.rows);
  await waitUntil('Kibana available', 180000, async () =>
    assert.equal((await request(kibana, '/api/status')).status.overall.level, 'available'));
  await request(kibana, '/api/data_views/data_view', { method: 'POST', headers: { 'kbn-xsrf': 'r11' },
    body: { override: true, data_view: { id: dataViewID, name: dataViewID, title: index, timeFieldName: '@timestamp' } } });
  await request(kibana, '/api/kibana/settings', { method: 'POST', headers: { 'kbn-xsrf': 'r11' },
    body: { changes: { 'query:allowLeadingWildcards': true } } });
  const dataset = { ...time, dataViewID };
  const heavyURL = discoverURL(kibana, dataset, { kql: heavyKql, interval: 'h' });
  const lightURL = discoverURL(kibana, dataset, { kql: lightKql, interval: 'h' });
  const browser = await chromium.launch();
  let reference;
  try {
    const context = await browser.newContext();
    const warm = await context.newPage();
    await warm.goto(lightURL, { waitUntil: 'domcontentloaded' });
    await ready(warm, 5);
    await idle();
    await warm.close();
    for (let i = 1; i <= 3; i++) {
      const result = await trial(context, 'control', i, data.rows, heavyURL, lightURL);
      assert.ok(result.success && result.steps.filter(s => s.heavy).length === 1, 'control must complete real histogram');
      const step = result.steps.find(s => s.heavy);
      assert.ok(step.end - step.start > 4000, 'UI histogram too fast for cancellation');
      if (reference) assert.equal(step.query, reference);
      reference = step.query;
    }
    for (const mode of ['A', 'B', 'C', 'D']) {
      for (let i = 1; i <= 3; i++) {
        const result = await trial(context, mode, i, data.rows, heavyURL, lightURL, reference);
        if (mode === 'D' && result.unavailable) break;
      }
    }
    console.log('completed', output);
  } finally { await browser.close(); }
}

async function ready(page, expected) {
  return poll('Discover results', async () => {
    const state = await readResults(page);
    return state.total === expected && state.ids.length > 0 ? state : null;
  }, 45000, 200);
}
async function errorVisible(page) {
  const locator = page.getByText(/time limit|timeout_exception|timed out|search timeout|query timeout/i).first();
  await locator.waitFor({ timeout: 35000 });
  return { at: Date.now(), text: (await locator.innerText()).slice(0, 1000) };
}
function browserEvents(page, events) {
  page.on('request', req => {
    if (/\/internal\/(bsearch|search)/.test(req.url()))
      events.push({ event: 'request', at: Date.now(), path: new URL(req.url()).pathname,
        method: req.method(), body: req.postData() });
  });
  page.on('response', res => {
    if (/\/internal\/(bsearch|search)/.test(res.url()))
      events.push({ event: 'response', at: Date.now(), path: new URL(res.url()).pathname, status: res.status() });
  });
  page.on('requestfailed', req => {
    if (/\/internal\/(bsearch|search)/.test(req.url()))
      events.push({ event: 'failed', at: Date.now(), path: new URL(req.url()).pathname, failure: req.failure() });
  });
}
async function activeHeavy(before) {
  const state = await control();
  const step = state.steps.slice(before.steps.length).find(s => s.heavy && !s.end);
  if (!step) return null;
  const server = await sample();
  return active(server) > 0 ? { step, server } : null;
}
async function trial(context, mode, repeat, rows, url, lightURL, reference) {
  await idle();
  const label = mode + '-' + repeat;
  const samples = await sampleFor(1000);
  const before = await control(mode);
  const page = await context.newPage();
  const events = [];
  browserEvents(page, events);
  const result = { kind: 'trial', mode, repeat, start: Date.now(), samples, events };
  const stop = startMonitor(samples);
  let other;
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    result.active = await poll('active heavy histogram', () => activeHeavy(before), 20000, 100);
    assert.ok((result.active.step.query.match(/payload"?:~/g) ?? []).length === patterns.length,
      'actual histogram must include all regex exclusions');
    if (reference) assert.equal(result.active.step.query, reference, 'same actual LogsQL');
    result.activeProfile = await profile(label + '-active');
    if (mode === 'A' || mode === 'B') {
      result.error = await errorVisible(page).catch(error => ({ at: Date.now(), missing: error.message }));
      result.uiEnd = result.error.at;
    } else if (mode === 'C' || mode === 'D') {
      if (mode === 'C' && repeat === 1) {
        other = await context.newPage();
        const t = Date.now();
        await other.goto(lightURL, { waitUntil: 'domcontentloaded' });
        const state = await ready(other, 5);
        result.independent = { elapsed: Date.now() - t, state, heavyStillActive: !!(await activeHeavy(before)) };
      }
      result.preCancel = await activeHeavy(before);
      assert.ok(result.preCancel, 'heavy histogram finished before the cancellation action');
      if (mode === 'C') {
        result.cancelAt = Date.now();
        await page.close();
      } else {
        const cancel = page.getByRole('button', { name: /cancel(?: search| query)?$/i }).first();
        result.buttons = await page.locator('button').evaluateAll(buttons => buttons
          .filter(b => b.getClientRects().length > 0)
          .map(b => ({ text: b.innerText, aria: b.getAttribute('aria-label'), subject: b.getAttribute('data-test-subj') })));
        if (await cancel.isVisible()) {
          result.cancelAt = Date.now();
          await cancel.click({ timeout: 1000 });
        } else {
          result.unavailable = true;
          result.cleanupCloseAt = Date.now();
          await page.close();
        }
      }
      result.uiEnd = Date.now();
    } else {
      result.uiState = await ready(page, rows);
      result.uiEnd = Date.now();
      result.success = true;
    }
    await poll('heavy HTTP completion', async () =>
      (await control()).steps.slice(before.steps.length).find(s => s.heavy && s.end), 35000);
    await idle();
    result.idleAt = Date.now();
    result.idleProfile = await profile(label + '-idle');
    if (mode !== 'control') await delay(10000); // observe the retry window; no backend request is delayed
    const observed = await control();
    result.steps = observed.steps.slice(before.steps.length);
    result.searches = observed.searches.slice(before.searches.length);
    result.heavyCalls = result.steps.filter(s => s.heavy).length;
    result.heavySearches = result.searches.filter(s => s.heavy).length;
    result.after = await sample();
    console.log(label, { active: result.active.server.values, profile: result.activeProfile.searchStacks.length,
      end: result.uiEnd - result.start, calls: result.heavyCalls, status: result.steps.filter(s=>s.heavy).map(s=>[s.status,s.complete,s.end-s.start,s.timeout]), error: result.error?.text,
      independent: result.independent, unavailable: result.unavailable });
    if ((mode === 'A' || mode === 'B') && repeat === 1 && !result.error?.missing) {
      // Manual repetition, after the measured retry window. Same URL and query.
      await control('control');
      const prior = await control();
      const t = Date.now();
      await page.reload({ waitUntil: 'domcontentloaded' });
      const state = await ready(page, rows);
      await idle();
      const later = await control();
      result.retry = { uiMs: Date.now() - t, state, steps: later.steps.slice(prior.steps.length),
        searches: later.searches.slice(prior.searches.length) };
    }
  } catch (error) {
    result.failure = error.message;
    console.log(label, 'failure', error.message);
  } finally {
    if (!page.isClosed()) await page.close();
    if (other && !other.isClosed()) await other.close();
    await idle().catch(error => { result.idleFailure = error.message; });
    await stop();
    if (!result.steps) {
      const state = await control();
      result.steps = state.steps.slice(before.steps.length);
      result.searches = state.searches.slice(before.searches.length);
    }
    result.finished = Date.now();
    save(result);
  }
  return result;
}
