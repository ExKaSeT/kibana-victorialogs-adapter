import assert from 'node:assert/strict';
import { discoverURL, readResults, readUnsupportedSortError, recordSearches, waitForResults } from './discover.mjs';
import { defineLogMappings, request, seedElasticsearch, seedVictoriaLogs, waitUntil } from './fixture.mjs';

const tag = 'compat-mixed-dates';
const prefix = '2019-01-01T12:10:30.';
const documents = [
  ['2', '124', 'millis'], ['4', '123498765', 'nanos'], ['3', '123456789', 'nanos'], ['1', '123', 'millis'],
];
export const mixedDateFixture = {
  index: `${tag}-*`, tag, dataViewID: tag,
  start: '2019-01-01T00:00:00.000Z', end: '2019-01-01T23:59:59.999Z',
};

export async function prepareMixedDates(backend, kibana, victorialogs, fixture) {
  const rows = documents.map(([event_id, fraction, kind]) => {
    const timestamp = `${prefix}${fraction}Z`;
    return { kind, event: { event_id, timestamp, '@timestamp': timestamp, fixture: tag } };
  });
  const events = rows.map(({ event }) => event);
  const timestampTypes = [['millis', 'date'], ['nanos', 'date_nanos']];
  for (const [kind, type] of timestampTypes) {
    const index = `${tag}-${kind}`;
    const baseFieldTypes = { event_id: 'keyword', fixture: 'keyword', timestamp: type, '@timestamp': type };
    if (victorialogs) {
      await defineLogMappings(backend, { index, baseFieldTypes });
    } else {
      const indexEvents = rows.filter((row) => row.kind === kind).map(({ event }) => event);
      await seedElasticsearch(backend, { index, baseFieldTypes, events: indexEvents });
    }
  }
  if (victorialogs) await seedVictoriaLogs(victorialogs, { tag, events });
  await waitUntil('mixed timestamp fixture', 20_000, async () => {
    const data = await request(backend, `/${fixture.index}/_search`, {
      method: 'POST', body: { query: { term: { fixture: tag } } },
    });
    const fields = data.hits.hits.map(({ _source }) => [_source.event_id, _source.timestamp]).sort();
    assert.deepEqual(fields, events.map(({ event_id, timestamp }) => [event_id, timestamp]).sort());
  });
  const fieldCaps = await waitUntil('mixed timestamp field capabilities', 70_000, async () => {
    const { fields } = await request(backend, `/${fixture.index}/_field_caps?fields=timestamp`);
    for (const [kind, type] of timestampTypes) {
      assert.equal(fields.timestamp?.[type]?.type, type);
      assert.deepEqual(fields.timestamp[type].indices, [`${tag}-${kind}`]);
    }
    return fields.timestamp;
  });
  await request(kibana, '/api/data_views/data_view', {
    method: 'POST', headers: { 'kbn-xsrf': 'compatibility-test' },
    body: { override: true, data_view: {
      id: fixture.dataViewID, title: fixture.index, timeFieldName: 'timestamp',
      fieldFormats: { timestamp: { id: 'date_nanos' } },
    } },
  });
  return { timestamp: fieldCaps };
}

export async function discoverMixedDates({ context, kibana, fixture, fieldCaps, stand }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const url = discoverURL(kibana, fixture, { timeField: 'timestamp', columns: ['event_id', 'timestamp'] });
  const evidence = { url, fieldCaps, searches, expected: documents.map(([, fraction]) => `12:10:30.${fraction.padEnd(9, '0')}`) };
  try {
    await page.setViewportSize({ width: 1200, height: 900 });
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    if (stand === 'candidate') {
      const errors = await waitUntil('custom time field sort is rejected', 15_000, () => {
        const rejected = searches.filter(({ body }) => body?.batch?.some(({ request }) =>
          request?.params?.body?.sort?.some((item) => item.timestamp)));
        const reasons = rejected.flatMap(({ errors }) => errors ?? []);
        assert.ok(reasons.length, 'expected a rejected document search sorted by timestamp');
        return reasons;
      });
      evidence.visibleError = await readUnsupportedSortError(page, errors, 'timestamp');
      return evidence;
    }
    evidence.results = await waitForResults(page, { total: 4, ids: documents.map(([id]) => id) }, 'mixed dates', searches, 0);
    const cells = page.locator('[data-test-subj~="docTable"] [data-grid-visible-row-index] [data-gridcell-column-id="timestamp"] [data-datagrid-cellcontent]');
    await waitUntil('nine fractional digits in the Discover grid', 10_000, async () => {
      evidence.cells = await cells.allInnerTexts();
      assert.deepEqual(evidence.cells.map((cell) => cell.match(/\d{2}:\d{2}:\d{2}\.\d+/)?.[0]), evidence.expected);
    });
    return evidence;
  } catch (error) {
    evidence.results = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
