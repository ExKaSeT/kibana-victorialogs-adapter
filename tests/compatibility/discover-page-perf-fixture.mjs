import assert from 'node:assert/strict';
import { assertVictoriaRows, defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';

const clock = Date.parse('2026-01-02T00:00:00.000Z');
const datetime = (offsetMs) => new Date(clock + offsetMs).toISOString();
const payload = 'Synthetic Discover row with controlled padding. '.repeat(5);

function row(tag, name, timestamp, include = 'keep', group = name) {
  const id = `${tag}-${name}`;
  return { _id: id, event_id: id, _time: timestamp, _msg: payload, fixture: tag, selected: include, group };
}

export function ordinaryFixture(tag, count) {
  const events = Array.from({ length: count }, (_, n) => row(tag, String(n), datetime(n)));
  events.push(row(tag, 'upper', datetime(59999)));
  return {
    tag,
    format: 'strict_date_optional_time',
    timeType: 'date',
    start: datetime(0),
    endExclusive: '2026-01-02T00:00:59.999000001Z',
    pickerStart: '2026-01-02T01:00:00.000+01:00',
    pickerEnd: '2026-01-02T01:00:59.999+01:00',
    events,
    rows: [
      ...events,
      row(tag, 'too-early', datetime(-1)),
      row(tag, 'too-late', datetime(60000)),
      row(tag, 'other-filter', datetime(40000), 'skip'),
    ],
  };
}

export function tiedFixture() {
  const tag = 'perf_ties';
  const nanos = (fraction) => `2026-01-02T00:00:00.${fraction}Z`;
  const events = [
    row(tag, 'lower', nanos('001000001'), 'keep', 'a'),
    row(tag, 'before-tie', nanos('001010002'), 'keep', 'b'),
    ...Array.from({ length: 11 }, (_, n) => row(tag, `tie-${n}`, nanos('001234567'), 'keep', n % 2 ? 'b' : 'c')),
    row(tag, 'after-tie', nanos('001234568'), 'keep', 'a'),
    row(tag, 'upper', nanos('002000001'), 'keep', 'd'),
  ];
  return {
    tag,
    format: 'strict_date_optional_time_nanos',
    timeType: 'date_nanos',
    start: nanos('001000001'),
    endExclusive: nanos('002000002'),
    pickerStart: nanos('001000001'),
    pickerEnd: nanos('002000001'),
    events,
    rows: [
      ...events,
      row(tag, 'too-early', nanos('001000000')),
      row(tag, 'too-late', nanos('002000002')),
      row(tag, 'other-filter', nanos('001800000'), 'skip'),
    ],
  };
}

export async function nativeQuery(base, query, limits = {}) {
  const params = new URLSearchParams({ query, ...limits });
  const response = await rawRequest(base, '/select/logsql/query?' + params);
  assert.ok(response.ok, `VictoriaLogs ${response.status}: ${response.text}`);
  return response.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
}

export async function preparePageFixture(victorialogs, adapterURLs, fixture) {
  for (const adapter of adapterURLs) {
    await defineLogMappings(adapter, {
      index: fixture.tag,
      baseFieldTypes: { '@timestamp': fixture.timeType, fixture: 'keyword', selected: 'keyword', event_id: 'keyword', group: 'keyword' },
    });
  }
  const filter = `fixture:=${JSON.stringify(fixture.tag)}`;
  const count = async () => Number((await nativeQuery(victorialogs, `${filter} | stats count() as count`))[0]?.count ?? 0);
  const existing = await count();
  if (!existing) {
    for (let offset = 0; offset < fixture.rows.length; offset += 4000) {
      const response = await rawRequest(victorialogs, '/insert/jsonline?_stream_fields=fixture', {
        method: 'POST',
        body: ndjson(fixture.rows.slice(offset, offset + 4000)),
        headers: { 'content-type': 'application/x-ndjson' },
      });
      assert.ok(response.ok, `ingest ${fixture.tag}: HTTP ${response.status} ${response.text}`);
    }
  } else {
    assert.equal(existing, fixture.rows.length, `existing fixture ${fixture.tag}`);
  }
  await waitUntil(fixture.tag, 25_000, async () => {
    await assertVictoriaRows(victorialogs, filter, fixture.rows.map(({ _id }) => _id), { idField: '_id' });
    await assertVictoriaRows(victorialogs, `${filter} selected:="keep"`, fixture.events.map(({ _id }) => _id),
      { idField: '_id', start: fixture.start, end: fixture.endExclusive });
  });
}

export function discoverPage(fixture, size, overrides = {}) {
  return {
    size,
    track_total_hits: false,
    sort: [
      { '@timestamp': { order: 'desc', format: fixture.format, unmapped_type: 'boolean' } },
      { _doc: { order: 'desc', unmapped_type: 'boolean' } },
    ],
    fields: [{ field: '*', include_unmapped: true }, { field: '@timestamp', format: fixture.format }],
    version: true,
    _source: false,
    query: {
      bool: {
        must: [],
        filter: [
          { term: { fixture: fixture.tag } },
          { term: { selected: 'keep' } },
          { range: { '@timestamp': { format: fixture.format, gte: fixture.pickerStart, lte: fixture.pickerEnd } } },
        ],
        should: [],
        must_not: [],
      },
    },
    stored_fields: ['*'],
    runtime_mappings: {},
    script_fields: {},
    ...overrides,
  };
}
