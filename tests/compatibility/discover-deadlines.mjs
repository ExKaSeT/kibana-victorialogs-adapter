import assert from 'node:assert/strict';
import { chromium } from 'playwright';
import { prepareUI, fixture, waitUntil, request } from './fixture.mjs';
import { discoverURL, readResults } from './discover.mjs';

const kibana = 'http://kibana-candidate:5601';
const adapter = 'http://adapter:9200';
const control = async (mode = '') => (await fetch('http://fault:8080/_test?mode=' + mode)).json();
const url = discoverURL(kibana, fixture);
const expected = fixture.events.filter(row => row['@timestamp'] >= fixture.start &&
  row['@timestamp'] <= fixture.end).length;
const complete = page => waitUntil('successful search', 30000, async () => {
  const { total, ids } = await readResults(page);
  assert.equal(total, expected);
  assert.equal(ids.length, expected);
});
const idle = () => waitUntil('pending upstream requests', 35000, async () => {
  assert.equal((await control()).active, 0);
});
await waitUntil('Kibana', 150000, async () => {
  assert.equal((await request(kibana, '/api/status')).status.overall.level, 'available');
});
await prepareUI(adapter, kibana, 'http://victorialogs:9428', fixture);
const body = JSON.stringify({ size: 0, track_total_hits: false, timeout: '500ms',
  aggs: { clock: { date_histogram: { field: '@timestamp', fixed_interval: '1h' } } } });
async function direct(mode) {
  const before = await control(mode);
  const started = performance.now();
  const response = await fetch(adapter + '/logs/_async_search', {
    method: 'POST', headers: { 'content-type': 'application/json' }, body,
  });
  const result = await response.json();
  const elapsed = Math.round(performance.now() - started);
  assert.equal(response.status, 500);
  assert.equal(result.error.type, 'timeout_exception');
  assert.doesNotMatch(JSON.stringify(result), /maxQueryDuration|logsql|@timestamp/);
  await idle();
  const after = await control();
  assert.equal(after.calls - before.calls, 1);
  assert.equal(after.budgeted - before.budgeted, 1);
  if (mode === 'hold') assert.equal(after.cancelled - before.cancelled, 1);
  console.log({ mode, elapsed });
}
const baseline = process.argv.includes('--baseline');
if (!baseline) {
  await direct('timeout');
  await direct('hold');
}
const browser = await chromium.launch();
try {
  const context = await browser.newContext();
  const page = await context.newPage();
  let batches = 0;
  page.on('request', r => { if (r.url().includes('bsearch')) batches++; });
  const report = (action, from, to, elapsed) => {
    const steps = to.steps.slice(from.queries);
    const origin = steps[0].start;
    console.log(JSON.stringify({ action, steps: steps.map(s => [s.id, s.kind,
      Math.round(s.start - origin), Math.round(s.end - origin), s.status]), batches, asyncSearch: to.searches - from.searches,
      histograms: to.calls - from.calls, queries: to.queries - from.queries,
      queryMs: +(to.queryMs - from.queryMs).toFixed(2), uiMs: Math.round(elapsed) }));
    batches = 0;
  };
  const before = await control('timeout');
  let start = performance.now();
  await page.goto(url, { waitUntil: 'domcontentloaded' });
  const message = baseline ? /bad gateway|failed|error/i : /time limit|timeout_exception|timed out/i;
  await page.getByText(message).first().waitFor({ timeout: 30000 });
  const elapsed = performance.now() - start;
  await page.waitForTimeout(10000);
  const failed = await control('ok');
  report('timeout', before, failed, elapsed);
  assert.equal(failed.calls - before.calls, baseline ? 4 : 1);
  assert.equal(failed.active, 0);
  start = performance.now();
  await page.reload();
  await complete(page);
  await idle();
  const recovered = await control('hold');
  report('recovery', failed, recovered, performance.now() - start);
  assert.equal(recovered.calls - failed.calls, 1);
  if (!baseline) {
    await checkCancellation(context, page, recovered);
    await natural(context);
  }
} finally {
  await browser.close();
}

async function checkCancellation(context, page, recovered) {
  console.log('Timeout visible, no automatic retry, manual recovery succeeded');
  await page.reload({ waitUntil: 'domcontentloaded' });
  await waitUntil('blocked first tab', 20000, async () => assert.equal((await control()).active, 1));
  const other = await context.newPage();
  await other.goto(url, { waitUntil: 'domcontentloaded' });
  await complete(other);
  const concurrent = await control();
  assert.equal(concurrent.calls - recovered.calls, 2);
  assert.equal(concurrent.active, 1);
  await page.close();
  await idle();
  await other.waitForTimeout(10000);
  const closed = await control();
  console.log({ extraCallsAfterClose: closed.calls - concurrent.calls,
    cancellations: closed.cancelled - concurrent.cancelled, active: closed.active });
  assert.equal(closed.active, 0);
  assert.equal(closed.calls, concurrent.calls);
  assert.equal(closed.cancelled - concurrent.cancelled, 1);
}

async function natural(context) {
  const headers = { AccountID: '3571', ProjectID: '1' };
  const host = 'http://victorialogs:9428';
  for (let j = 0; j < 20; j++) {
    const batch = Array.from({ length: 500 }, (_, i) =>
      JSON.stringify({ _msg: (500 * j + i) + 'abcd'.repeat(1024) + 'end' }));
    const r = await fetch(host + '/insert/jsonline', { method: 'POST', headers, body: batch.join('\n') + '\n' });
    assert.ok(r.ok);
  }
  await waitUntil('isolated workload', 25000, async () => {
    const r = await fetch(host + '/select/logsql/query?query=' + encodeURIComponent('* | stats count() as n'), { headers });
    assert.equal(Number((await r.json()).n), 10000);
  });
  const page = await context.newPage();
  const before = await control('natural');
  const start = performance.now();
  await page.goto(url, { waitUntil: 'domcontentloaded' });
  await page.getByText(/time limit|timeout_exception|timed out/i).first().waitFor({ timeout: 50000 });
  const uiMs = Math.round(performance.now() - start);
  await page.waitForTimeout(10000);
  const after = await control('ok');
  const hist = after.steps.slice(before.queries).filter(s => s.kind === 'hist');
  assert.equal(hist.length, 1);
  const ms = hist[0].end - hist[0].start;
  console.log({ uiMs, serverMs: Math.round(ms), status: hist[0].status, active: after.active });
  assert.equal(hist[0].status, 503);
  assert.ok(ms >= 29500 && ms < 45000);
  assert.equal(after.active, 0);
}
