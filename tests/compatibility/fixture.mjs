import assert from 'node:assert/strict';
import { setTimeout as delay } from 'node:timers/promises';

const fixtureTag = 'kibana-compatibility-starter';
const fieldTypes = {
  '@timestamp': 'date',
  event_id: 'keyword',
  level: 'keyword',
  error_type: 'keyword',
  fixture: 'keyword',
  foo: 'keyword',
  signal: 'keyword',
};

function event(time, id, level, errorType, foo, signal) {
  return {
    '@timestamp': `2026-01-01T${time}.000Z`,
    event_id: `event-${id}`,
    level,
    error_type: errorType,
    fixture: fixtureTag,
    foo,
    signal,
  };
}

export const fixture = {
  index: 'logs',
  tag: fixtureTag,
  dataViewID: 'compat-logs',
  start: '2026-01-01T00:00:00.000Z',
  end: '2026-01-01T00:05:00.000Z',
  kql: 'level: error',
  expectedIDs: ['event-3', 'event-2'],
  events: [
    event('23:00:00', 0, 'error', 'OutsideWindow', 'bar', 'foo'),
    event('00:02:00', 1, 'info', 'Info', 'qux', 'qux'),
    event('00:01:00', 2, 'error', 'TimeoutException', 'baz', 'bar'),
    event('00:03:00', 3, 'error', 'SQLException', 'bar', 'foo'),
  ],
};

function isolatedFixture(tag, day, start, end, rows) {
  return {
    index: fixture.index,
    tag,
    dataViewID: tag,
    start: `2026-01-${day}T${start}Z`,
    end: `2026-01-${day}T${end}Z`,
    events: rows.map(([id, time, fields]) => ({
      ...event('00:00:00', id, 'info', 'Info', 'bar', 'neutral'),
      '@timestamp': `2026-01-${day}T${time}Z`,
      event_id: id,
      fixture: tag,
      ...fields,
    })),
  };
}

export const timeFixture = isolatedFixture('compat-discover-time', '03', '00:00:00.000', '00:01:00.000', [
  ['before', '00:00:09.999'],
  ['first-boundary', '00:00:10.000'],
  ['middle', '00:00:15.000'],
  ['last-boundary', '00:00:20.000'],
  ['after', '00:00:20.001'],
]);

export function relativeTimeFixture() {
  const now = Date.now();
  const at = (minutes) => new Date(now + minutes * 60_000).toISOString();
  const tag = `compat-relative-time-${now}`;
  const events = [['older', -25], ['early', -10], ['inside', -5], ['newer', 10]].map(([id, minutes]) => ({
    ...event('00:00:00', `${tag}-${id}`, 'info', 'Info', 'bar', 'neutral'),
    '@timestamp': at(minutes), fixture: tag, event_id: `${tag}-${id}`,
  }));
  return { index: fixture.index, dataViewID: 'compat-relative-time', tag, events, start: at(-30), end: at(15),
    kqlFrom: at(-8), kqlTo: at(13) };
}

export const gridFixture = isolatedFixture('compat-discover-grid', '04', '00:00:00.000', '00:01:00.000',
  Array.from({ length: 14 }, (_, index) => {
    const ordinal = String(index + 1).padStart(2, '0');
    return [`grid-${ordinal}`, `00:00:${ordinal}.000`];
  }));

export const breakdownFixture = {
  ...isolatedFixture('compat-breakdown', '19', '00:00:00.000', '00:01:00.000',
    ['jpg', 'jpg', 'jpg', 'jpg', 'css', 'css', 'css', 'png', 'png', 'gif'].map((extension, i) => [
      `breakdown-${i + 1}`, `00:00:${String(i + 10)}.000`, { 'extension.raw': extension },
    ])),
  extraFieldTypes: { 'extension.raw': 'keyword' },
};

export const classicHistogramFixture = isolatedFixture('compat-classic-histogram', '09', '00:00:00.000', '00:03:00.000', [
  ['early', '00:00:30.000'],
  ...Array.from({ length: 12 }, (_, index) => {
    const ordinal = String(index + 10);
    return [`minute-${ordinal}`, `00:01:${ordinal}.000`];
  }),
  ['late', '00:02:30.000'],
  ['excluded-level', '00:01:30.000', { level: 'warn' }],
  ['excluded-time', '00:00:05.000'],
]);

export const dashboardDiscoverFixture = {
  ...isolatedFixture('compat-dashboard-discover', '05', '00:00:00.000', '00:01:00.000', [
    ['dashboard-chrome', '00:00:10.000', { agent: 'Chrome' }],
    ['dashboard-mozilla', '00:00:20.000', { agent: 'Mozilla' }],
    ['dashboard-prefix', '00:00:30.000', { agent: 'Mozilla Firefox' }],
  ]),
  extraFieldTypes: { agent: 'keyword' },
  kql: '',
};

export const dashboardPieFixture = {
  ...isolatedFixture('compat-dashboard-pie', '06', '00:00:00.000', '00:01:00.000', [
    ['pie-target-1', '00:00:10.000', { bytes: 4886 }],
    ['pie-target-2', '00:00:11.000', { bytes: 4886 }],
    ['pie-prefix', '00:00:12.000', { bytes: 48860 }],
    ['pie-small', '00:00:13.000', { bytes: 128 }],
    ['pie-medium', '00:00:14.000', { bytes: 1024 }],
    ['pie-large', '00:00:15.000', { bytes: 8192 }],
  ]),
  extraFieldTypes: { bytes: 'long' },
  portableNumericFields: ['bytes'],
};

export const dashboardTimeFixture = {
  ...isolatedFixture('compat-dashboard-time', '07', '00:02:00.000', '00:03:00.000',
    Array.from({ length: 12 }, (_, index) => [
      `dashboard-time-${index + 1}`,
      `00:02:${String(index + 1).padStart(2, '0')}.000`,
      { memory: 20_000 + (index % 10) * 40_000, bytes: 2000 + index, agent: 'Mozilla' },
    ])),
  extraFieldTypes: { memory: 'double', bytes: 'long', agent: 'keyword' },
  portableNumericFields: ['memory', 'bytes'],
  kql: '',
};

export const ndjson = (rows) => rows.map((row) => JSON.stringify(row)).join('\n') + '\n';

export async function rawRequest(base, path, { method = 'GET', body, headers } = {}) {
  const response = await fetch(base + path, {
    method,
    body: typeof body === 'string' ? body : JSON.stringify(body),
    headers: { 'content-type': 'application/json', ...headers },
    signal: AbortSignal.timeout(10_000),
  });
  return { status: response.status, ok: response.ok, text: await response.text() };
}

export async function request(base, path, options) {
  const { status, ok, text } = await rawRequest(base, path, options);
  if (!ok) {
    throw new Error(`${options?.method ?? 'GET'} ${base}${path}: HTTP ${status}\n${text}`);
  }
  return text ? JSON.parse(text) : undefined;
}

export async function waitUntil(label, timeout, check) {
  const deadline = Date.now() + timeout;
  let lastError;
  do {
    try {
      return await check();
    } catch (error) {
      lastError = error;
    }
    await delay(1000);
  } while (Date.now() < deadline);
  throw new Error(`${label}: ${lastError.message}`, { cause: lastError });
}

export async function seedElasticsearch(elasticsearch, { index, events, extraFieldTypes, baseFieldTypes = fieldTypes }) {
  const exists = await fetch(elasticsearch + '/' + index, { method: 'HEAD', signal: AbortSignal.timeout(10_000) });
  if (exists.status === 404) {
    const properties = mappingProperties({ ...baseFieldTypes, ...extraFieldTypes });
    await request(elasticsearch, '/' + index, { method: 'PUT', body: { mappings: { properties } } });
  } else if (!exists.ok) {
    throw new Error(`HEAD ${elasticsearch}/${index}: HTTP ${exists.status}`);
  } else if (extraFieldTypes) {
    await request(elasticsearch, `/${index}/_mapping`, {
      method: 'PUT',
      body: { properties: mappingProperties(extraFieldTypes) },
    });
  }
  const response = await request(elasticsearch, `/${index}/_bulk?refresh=wait_for`, {
    method: 'POST',
    body: ndjson(events.flatMap((event) => [{ index: { _id: event.event_id } }, event])),
    headers: { 'content-type': 'application/x-ndjson' },
  });
  assert.equal(response.errors, false, JSON.stringify(response));
}

function mappingProperties(types) {
  return Object.fromEntries(Object.entries(types).map(([name, type]) => [name, typeof type === 'string' ? { type } : type]));
}

export async function defineLogMappings(adapter, { index, baseFieldTypes = fieldTypes, extraFieldTypes }) {
  return request(adapter, `/${index}`, {
    method: 'PUT', body: { mappings: { properties: mappingProperties({ ...baseFieldTypes, ...extraFieldTypes }) } },
  });
}

export async function assertVictoriaRows(base, query, expectedIDs, { idField = 'event_id', ...window } = {}) {
  const read = async (logsQL) => {
    const result = await rawRequest(base, '/select/logsql/query?' + new URLSearchParams({ query: logsQL, ...window }));
    assert.ok(result.ok, result.text);
    return result.text.trim().split('\n').filter(Boolean).map(JSON.parse);
  };
  const rows = await read(query);
  assert.deepEqual(rows.map((row) => row[idField]).sort(), [...expectedIDs].sort(), `full rows for ${query}`);
  const [count] = await read(`${query} | stats count() as count`);
  assert.equal(Number(count?.count ?? 0), expectedIDs.length, `count for ${query}`);
}

export async function seedVictoriaLogs(victorialogs, {
  tag, events, streamFields = ['fixture'], documentIDs = false,
}) {
  const query = new URLSearchParams({ query: `fixture:=${JSON.stringify(tag)}` });
  const result = await fetch(victorialogs + '/select/logsql/query?' + query, { signal: AbortSignal.timeout(10_000) });
  const body = await result.text();
  assert.ok(result.ok, `VictoriaLogs fixture lookup: HTTP ${result.status} ${body}`);
  if (!body.trim()) {
    const payload = events.map(({ '@timestamp': timestamp, ...event }) => ({
      _time: timestamp,
      _msg: event.event_id,
      ...event,
      ...(documentIDs && { _id: String(event.event_id) }),
    }));
    const fields = new URLSearchParams({ _stream_fields: streamFields.join(',') });
    const response = await fetch(victorialogs + '/insert/jsonline?' + fields, {
      method: 'POST',
      body: ndjson(payload),
      headers: { 'content-type': 'application/x-ndjson' },
      signal: AbortSignal.timeout(10_000),
    });
    const text = await response.text();
    assert.ok(response.ok, `VictoriaLogs ingest: HTTP ${response.status} ${text}`);
  }
  const ids = events.map(({ event_id }) => String(event_id));
  await waitUntil(`VictoriaLogs full fixture ${tag}`, 25_000, async () => {
    await assertVictoriaRows(victorialogs, `fixture:=${JSON.stringify(tag)}`, ids);
    if (streamFields.includes('fixture')) {
      await assertVictoriaRows(victorialogs, `{fixture=${JSON.stringify(tag)}}`, ids);
      for (const field of streamFields.filter((name) => name !== 'fixture')) {
        const values = new Set(events.map((event) => event[field]).filter((value) => value !== undefined && value !== ''));
        for (const value of values) {
          const matching = events.filter((event) => event[field] === value).map(({ event_id }) => String(event_id));
          await assertVictoriaRows(victorialogs, `{fixture=${JSON.stringify(tag)},${field}=${JSON.stringify(String(value))}}`, matching);
        }
      }
    }
  });
}

async function checkFixture(backend, {
  index, tag, events, extraFieldTypes, baseFieldTypes = fieldTypes, portableNumericFields = [], portableFieldTypes = [],
  documentIDs = false,
}, inferTypes) {
  const types = { ...baseFieldTypes, ...extraFieldTypes };
  const data = await request(backend, `/${index}/_search`, {
    method: 'POST',
    body: { size: events.length + 1, query: { term: { fixture: tag } } },
  });
  assert.equal(data.hits.total.value, events.length, 'fixture total');
  const controlValues = (documents) => documents
    .map((document) => ({ ...document, '@timestamp': new Date(document['@timestamp']).toISOString() }))
    .map((document) => Object.fromEntries(Object.keys(types).map((field) => [
      field, portableNumericFields.includes(field) ? String(document[field]) : document[field],
    ])))
    .sort((left, right) => left.event_id.localeCompare(right.event_id));
  assert.deepEqual(controlValues(data.hits.hits.map((hit) => hit._source)), controlValues(events));
  if (documentIDs) {
    assert.deepEqual(data.hits.hits.map((hit) => hit._id).sort(), events.map(({ event_id }) => event_id).sort(),
      'fixture document IDs');
  }
  const caps = await request(backend, `/${index}/_field_caps?fields=*`);
  for (const [name, definition] of Object.entries(types)) {
    const declaredType = typeof definition === 'string' ? definition : definition.type;
    const type = inferTypes && name !== '@timestamp' ? 'text' : declaredType;
    const field = caps.fields[name];
    if (inferTypes && (portableNumericFields.includes(name) || portableFieldTypes.includes(name))) {
      assert.ok(Object.values(field ?? {}).some(({ searchable }) => searchable), `searchable ${name}`);
    } else {
      assert.equal(field?.[type]?.searchable, true, `searchable ${name} as ${type}`);
    }
  }
  return Object.fromEntries(Object.keys(extraFieldTypes ?? {}).map((name) => [name, caps.fields[name]]));
}

export function prepareMappedUI(backend, kibana, victorialogs, dataset) {
  return prepareUI(backend, kibana, victorialogs, dataset, { registerMappings: true });
}

export async function prepareUI(backend, kibana, victorialogs, dataset, { registerMappings = false } = {}) {
  if (victorialogs) {
    if (registerMappings) await defineLogMappings(backend, dataset);
    await seedVictoriaLogs(victorialogs, dataset);
  } else {
    await seedElasticsearch(backend, dataset);
  }
  const inferTypes = Boolean(victorialogs) && !registerMappings;
  // Inferred fields can appear only after the default five-minute cache expires.
  const fieldCaps = await waitUntil(`${backend} fixture`, inferTypes ? 330_000 : 70_000,
    () => checkFixture(backend, dataset, inferTypes));
  await request(kibana, '/api/data_views/data_view', {
    method: 'POST',
    headers: { 'kbn-xsrf': 'compatibility-test' },
    body: {
      override: true,
      data_view: {
        id: dataset.dataViewID,
        name: dataset.dataViewID,
        title: dataset.index,
        timeFieldName: '@timestamp',
      },
    },
  });
  return fieldCaps;
}
