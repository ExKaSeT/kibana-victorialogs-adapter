import assert from 'node:assert/strict';
import { addLibraryPanel } from './dashboard.mjs';
import { saveSearch, setDiscoverSettings } from './discover-grid.mjs';
import { discoverURL, readResults, recordSearches, waitForResults } from './discover.mjs';
import { defineLogMappings, ndjson, prepareMappedUI, rawRequest, request, seedElasticsearch, waitUntil } from './fixture.mjs';
import { setAbsoluteTimeRange } from './kibana-time.mjs';

const index = 'compat-discover-esql';
const tag = index;
const time = (second) => `2026-01-25T00:00:0${second}.000Z`;
export const esqlDiscoverFixture = {
  index, tag, dataViewID: index, start: time(0), end: time(9),
  baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
  extraFieldTypes: { bytes: 'long', 'geo.dest': 'keyword' }, portableNumericFields: ['bytes'],
  events: ['CN', 'US', 'US', 'IN', 'IN', 'IN'].map((country, i) => ({
    '@timestamp': time(i + 1), event_id: `esql-ui-${i + 1}`, fixture: tag, bytes: i + 1, 'geo.dest': country,
  })),
};
export const esqlHistogramDiscoverFixture = {
  ...esqlDiscoverFixture, dataViewID: 'compat-discover-esql-histogram',
};

const subject = (page, name) => page.locator(`[data-test-subj~="${name}"]`);
const query = `from ${index} | sort @timestamp | limit 10 | stats countB = count(bytes) by geo.dest | sort countB`;
const brokenQueries = [
  [`from ${index} | limit 10*`, /extraneous input '\*'/],
  [`from ${index} | limit A`, /mismatched input 'A'/],
  [`from ${index} | where a*`, /no viable alternative at input 'a\*'/],
  ['limit 10', /mismatched input 'limit'/],
];

async function submit(page, text) {
  await page.waitForFunction(() => window.MonacoEnvironment?.monaco?.editor.getModels().length > 0, undefined, { timeout: 10_000 });
  await page.evaluate((value) => {
    window.MonacoEnvironment.monaco.editor.getModels().forEach((model) => model.setValue(value));
  }, text);
  await subject(page, 'querySubmitButton').click({ timeout: 10_000 });
}

async function checkChartAndCell(page, check) {
  const cell = subject(page, 'docTable').locator('[data-grid-visible-row-index="0"] [data-gridcell-column-id="countB"] [data-datagrid-cellcontent]');
  await waitUntil('ES|QL Discover cell and XY chart', 15_000, async () => {
    check.message = await subject(page, 'discoverErrorCalloutMessage').allInnerTexts();
    check.cell = await cell.allInnerTexts();
    check.histogram = await subject(page, 'unifiedHistogramChart').isVisible();
    check.xy = await subject(page, 'xyVisChart').isVisible();
    assert.deepEqual(check.cell.map((value) => value.trim()), ['1']);
    assert.equal(check.histogram, true);
    assert.equal(check.xy, true);
  });
}

async function runCheck(evidence, name, action) {
  const check = { name, firstRequest: evidence.searches.length };
  evidence.checks.push(check);
  try {
    await action(check);
  } catch (error) {
    check.error = error.message;
  }
}

async function waitForQuery(evidence, check, text, bounds = []) {
  await waitUntil('new completed ES|QL search', 12_000, () => {
    const fresh = evidence.searches.slice(check.firstRequest);
    check.request = fresh.find(({ completed, body }) => completed && body?.batch?.some(({ request }) => {
      const params = request?.params;
      return params?.query === text && bounds.every((bound) => JSON.stringify(params.filter).includes(bound));
    }));
    assert.ok(check.request, `expected a fresh request for ${text}`);
  });
}

export async function discoverESQL({ context, kibana, fixture }) {
  const page = await context.newPage();
  const evidence = { url: discoverURL(kibana, fixture), checks: [], searches: recordSearches(page) };
  try {
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await subject(page, 'select-text-based-language-btn').click({ timeout: 20_000 });
    await runCheck(evidence, 'initial count and histogram', async (check) => {
      await submit(page, query);
      await waitForQuery(evidence, check, query, [fixture.start, fixture.end]);
      await checkChartAndCell(page, check);
    });
    await runCheck(evidence, 'empty range', async (check) => {
      const empty = '2026-01-25T00:01:00.000Z';
      await setAbsoluteTimeRange(page, { from: empty, to: empty });
      await waitForQuery(evidence, check, query, [empty]);
      await subject(page, 'discoverNoResults').waitFor({ state: 'visible', timeout: 15_000 });
      check.empty = true;
    });
    await runCheck(evidence, 'restored range', async (check) => {
      await setAbsoluteTimeRange(page, { from: fixture.start, to: fixture.end });
      await waitForQuery(evidence, check, query, [fixture.start, fixture.end]);
      await checkChartAndCell(page, check);
    });
    for (const [broken, reason] of brokenQueries) {
      await runCheck(evidence, broken, async (check) => {
        await submit(page, broken);
        await waitForQuery(evidence, check, broken);
        await waitUntil('Discover ES|QL parse error', 10_000, async () => {
          check.message = (await subject(page, 'discoverErrorCalloutMessage').allInnerTexts()).join('\n');
          assert.match(check.message, /Couldn't parse Elasticsearch ES\|QL query/);
          assert.match(check.message, reason);
          assert.doesNotMatch(check.message, /undefined/);
          if (check.message.includes('line')) {
            assert.equal(await subject(page, 'kibanaCodeEditor').locator('.cdr.squiggly-error').count(), 1);
          }
        });
      });
    }
    assert.deepEqual(evidence.checks.filter(({ error }) => error).map(({ name, error }) => `${name}: ${error}`), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}

async function checkUnpaginated(scope, check, ids) {
  const cells = scope.locator('[data-gridcell-column-id="event_id"] .unifiedDataTable__cellValue');
  await waitUntil('ES|QL rows without page buttons', 12_000, async () => {
    check.ids = (await cells.allInnerTexts()).map((value) => value.trim());
    check.pagination = await subject(scope, 'pagination-button-0').count();
    assert.deepEqual(check.ids, ids);
    assert.equal(check.pagination, 0);
  });
}

export async function discoverESQLPagination({ context, kibana, fixture }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const evidence = { url: discoverURL(kibana, fixture), searches, checks: [], stage: 'classic' };
  const ids = fixture.events.map(({ event_id }) => event_id).reverse();
  const title = `ESQL pagination ${Date.now()}`;
  const text = `FROM ${fixture.index} | SORT @timestamp DESC | LIMIT 10 | KEEP event_id`;
  let restore;
  try {
    restore = await setDiscoverSettings(context, kibana, {
      defaultIndex: fixture.dataViewID, 'discover:sampleRowsPerPage': 5, hideAnnouncements: true,
    });
    await page.setViewportSize({ width: 1200, height: 1400 });
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    evidence.classic = await waitForResults(page, { total: ids.length, ids: ids.slice(0, 5) }, 'classic pagination', searches, 0);
    await subject(page, 'pagination-button-0').waitFor({ state: 'visible' });
    assert.match(await subject(page, 'tablePaginationPopoverButton').innerText(), /Rows per page:\s*5\b/);

    evidence.stage = 'esql discover';
    await subject(page, 'select-text-based-language-btn').click({ timeout: 15_000 });
    await runCheck(evidence, 'Discover ES|QL', async (check) => {
      await submit(page, text);
      await waitForQuery(evidence, check, text);
      await checkUnpaginated(subject(page, 'docTable'), check, ids);
    });

    evidence.stage = 'esql dashboard';
    await runCheck(evidence, 'Dashboard ES|QL', async (check) => {
      await saveSearch(page, title);
      check.savedURL = page.url();
      const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
      await page.goto(`${kibana}/app/dashboards#/create?_g=${encodeURIComponent(time)}`);
      const panel = subject(page, 'embeddedSavedSearchDocTable');
      await addLibraryPanel(page, { title, type: 'search', rendered: panel });
      await checkUnpaginated(panel, check, ids);
    });
    assert.deepEqual(evidence.checks.filter(({ error }) => error).map(({ name, error }) => `${name}: ${error}`), []);
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    evidence.callouts = await subject(page, 'discoverErrorCalloutMessage').allInnerTexts().catch(() => []);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
    await restore?.();
  }
}

const flights = 'compat-esql-flight-times';
const flightWindow = { from: '2018-04-10T00:00:00.000Z', to: '2018-11-15T00:00:00.000Z' };
const flightEvents = ['2018-04-09', '2018-06-12', '2018-11-16'].map((date, i) => ({
  timestamp: `${date}T12:00:00.000Z`, event_id: `esql-flight-${i + 1}`, fixture: flights,
}));
const flightFixture = {
  index: flights, events: flightEvents,
  baseFieldTypes: { timestamp: 'date', event_id: 'keyword', fixture: 'keyword' },
};

async function seedCandidateFlights(backend, victorialogs, expected) {
  const tenant = process.env.COMPAT_ESQL_FLIGHT_TENANT;
  assert.match(tenant ?? '', /^\d+:\d+$/, 'use docker-compose.compatibility-esql.yml for the isolated flight fixture');
  const [AccountID, ProjectID] = tenant.split(':');
  const headers = { AccountID, ProjectID };
  await defineLogMappings(backend, flightFixture);
  const query = new URLSearchParams({ query: `fixture:"${flights}"` });
  const lookup = () => rawRequest(victorialogs, `/select/logsql/query?${query}`, { headers });
  const existing = await lookup();
  assert.ok(existing.ok, existing.text);
  if (!existing.text.trim()) {
    const result = await rawRequest(victorialogs, '/insert/jsonline?_stream_fields=fixture', {
      method: 'POST', headers: { ...headers, 'content-type': 'application/x-ndjson' },
      body: ndjson(flightEvents.map((event) => ({ ...event, _time: event.timestamp, _msg: event.event_id }))),
    });
    assert.ok(result.ok, result.text);
  }
  await waitUntil('ES|QL flights in the VictoriaLogs flight tenant', 20_000, async () => {
    const result = await lookup();
    assert.ok(result.ok, result.text);
    const rows = result.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
    assert.deepEqual(rows.map(({ event_id, timestamp }) => [event_id, timestamp]).sort(), expected);
  });
  return tenant;
}

export async function prepareESQLHistogram(backend, kibana, victorialogs, fixture) {
  await prepareMappedUI(backend, kibana, victorialogs, fixture);
  const expected = flightEvents.map(({ event_id, timestamp }) => [event_id, timestamp]);
  let flightTenant;
  if (victorialogs) {
    flightTenant = await seedCandidateFlights(backend, victorialogs, expected);
  } else {
    await seedElasticsearch(backend, flightFixture);
    const result = await request(backend, `/${flights}/_search`, { method: 'POST', body: { size: 4 } });
    assert.deepEqual(result.hits.hits.map(({ _source }) => [_source.event_id, _source.timestamp]).sort(), expected);
  }
  const { fields } = await request(backend, `/${flights}/_field_caps?fields=timestamp,@timestamp`);
  assert.equal(fields.timestamp?.date?.searchable, true);
  assert.equal(fields['@timestamp'], undefined);
  return { ...fields, ...(flightTenant && { flightTenant }) };
}

async function checkFlightGrid(page, check, ids, histogram) {
  const chart = subject(page, 'unifiedHistogramChart');
  const cells = subject(subject(page, 'docTable'), 'discoverCellDescriptionList')
    .locator('dt').filter({ hasText: /^event_id$/ }).locator('xpath=following-sibling::dd[1]');
  await waitUntil('flight rows and ES|QL histogram visibility', 15_000, async () => {
    check.ids = (await cells.allInnerTexts()).map((value) => value.trim()).sort();
    check.histogram = await chart.isVisible();
    check.callouts = await subject(page, 'discoverErrorCalloutMessage').allInnerTexts();
    assert.ok(await subject(page, 'ESQLEditor').isVisible());
    assert.deepEqual(check.ids, ids);
    assert.equal(check.histogram, histogram);
    if (!histogram) assert.equal(await chart.count(), 0);
  });
}

export async function discoverESQLHistogram({ context, kibana, fixture, fieldCaps }) {
  const page = await context.newPage();
  const evidence = { url: discoverURL(kibana, fixture), searches: recordSearches(page), checks: [], fieldCaps, flightWindow };
  const plain = `from ${flights} | limit 10`;
  const bounded = `${plain} | where timestamp >= ?_tstart and timestamp <= ?_tend`;
  try {
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await subject(page, 'select-text-based-language-btn').click({ timeout: 20_000 });
    await runCheck(evidence, 'no @timestamp and no time parameters', async (check) => {
      await submit(page, plain);
      await waitForQuery(evidence, check, plain);
      await checkFlightGrid(page, check, flightEvents.map(({ event_id }) => event_id), false);
    });
    await runCheck(evidence, 'custom timestamp with named time parameters', async (check) => {
      await submit(page, bounded);
      await waitForQuery(evidence, check, bounded);
      check.firstRequest = evidence.searches.length;
      await setAbsoluteTimeRange(page, flightWindow);
      await waitForQuery(evidence, check, bounded);
      const params = check.request.body.batch.find(({ request }) => request.params.query === bounded).request.params.params;
      assert.deepEqual(Object.assign({}, ...params), { _tstart: flightWindow.from, _tend: flightWindow.to });
      await checkFlightGrid(page, check, ['esql-flight-2'], true);
    });
    assert.deepEqual(evidence.checks.filter(({ error }) => error).map(({ name, error }) => `${name}: ${error}`), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
