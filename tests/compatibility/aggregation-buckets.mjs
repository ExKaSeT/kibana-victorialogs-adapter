import { aggregationCase, integerTotal, javaSource, pick, yamlFalse, yamlSource } from './aggregation-fixture.mjs';

function histogram({ aggs, total, buckets, query }) {
  return {
    body: { size: 0, aggs, ...(query && { query }) },
    expected: { total, buckets },
    project: (response) => ({
      total: response.hits?.total,
      buckets: Object.fromEntries(Object.keys(aggs).map((name) => [name,
        response.aggregations?.[name]?.buckets?.map((bucket) => pick(bucket, ['key', 'key_as_string', 'doc_count'])) ?? null,
      ])),
    }),
  };
}

function bucket(key, key_as_string, doc_count) {
  return { key, key_as_string, doc_count };
}

function daylight(offset, buckets) {
  return histogram({
    aggs: { date_histogram_daily: { date_histogram: {
      field: 'date', calendar_interval: '1d', time_zone: 'America/New_York', ...(offset && { offset }),
    } } },
    total: { value: 6, relation: 'eq' }, buckets: { date_histogram_daily: buckets },
  });
}

const daylightSource = aggregationCase({
  index: 'compat-agg-daylight-calendar',
  documents: [3, 4, 5, 6, 7, 8].map((hour) => {
    const date = `2020-03-09T0${hour}:00:00Z`;
    return { date, '@timestamp': date };
  }),
  fields: { date: 'date' },
  checks: [
    daylight(null, [
      bucket(1583643600000, '2020-03-08T00:00:00.000-05:00', 1),
      bucket(1583726400000, '2020-03-09T00:00:00.000-04:00', 5),
    ]),
    daylight('+1h', [
      bucket(1583647200000, '2020-03-08T01:00:00.000-05:00', 2),
      bucket(1583730000000, '2020-03-09T01:00:00.000-04:00', 4),
    ]),
  ],
  requirement: 'Calendar-day buckets follow DST in America/New_York, including an explicit one-hour offset.',
  source: yamlSource('date_histogram', 'Daylight without offset date_histogram test; Daylight with offset date_histogram test',
    'Original six date values, type, queries and expectations. Ingestion timestamps mirror the date values so timezone rounding and offsets are directly observable.'),
});

const timezoneFixed = aggregationCase({
  index: 'compat-agg-fixed-timezone',
  documents: [{ date: '2015-01-01' }, { date: '2015-01-01T12:10:30.123456789Z' }, { date: 1420070400 }],
  fields: { date: 'date_nanos' },
  checks: [
    histogram({
      aggs: { date_histogram: { date_histogram: { field: 'date', fixed_interval: '30s', min_doc_count: 1 } } },
      total: { value: 3, relation: 'eq' },
      buckets: { date_histogram: [
        bucket(1420050000, '1970-01-17T10:27:30.000Z', 1),
        bucket(1420070400000, '2015-01-01T00:00:00.000Z', 1),
        bucket(1420114230000, '2015-01-01T12:10:30.000Z', 1),
      ] },
    }),
    histogram({
      aggs: { date_histogram: { date_histogram: { field: 'date', fixed_interval: '30s', min_doc_count: 1, time_zone: 'Europe/Berlin' } } },
      total: { value: 3, relation: 'eq' },
      buckets: { date_histogram: [
        bucket(1420050000, '1970-01-17T11:27:30.000+01:00', 1),
        bucket(1420070400000, '2015-01-01T01:00:00.000+01:00', 1),
        bucket(1420114230000, '2015-01-01T13:10:30.000+01:00', 1),
      ] },
    }),
  ],
  requirement: 'Fixed-date histogram emits exact 30-second keys and timezone-specific labels.',
  source: yamlSource('date_histogram', 'date_histogram on date_nanos without timezone fixed interval; date_histogram on date_nanos with timezone fixed interval',
    'Reuses the date_nanos values, type and bucket checks. Excludes the dangling fourth bulk action from the original setup.'),
});

function extendedBounds(query, counts) {
  return histogram({
    query,
    aggs: { histo: { date_histogram: {
      field: 'date', fixed_interval: '1d', min_doc_count: 0,
      extended_bounds: { min: '2022-01-01', max: '2022-01-05' }, format: 'yyyy-MM-dd',
    } } },
    total: { value: counts.reduce((a, b) => a + b, 0), relation: 'eq' },
    buckets: { histo: counts.map((count, i) => {
      const day = `2022-01-0${i + 1}`;
      return bucket(Date.parse(day), day, count);
    }) },
  });
}

const bounded = aggregationCase({
  index: 'compat-agg-extended-bounds-days',
  documents: [2, 4, 4].map((day) => {
    const date = `2022-01-0${day}T12:00:00.000Z`;
    return { date, '@timestamp': date };
  }),
  fields: { date: 'date' },
  checks: [
    extendedBounds(null, [0, 1, 0, 2, 0]),
    extendedBounds({ term: { event_id: 'outside-fixture' } }, [0, 0, 0, 0, 0]),
  ],
  requirement: 'Date histogram extended bounds produce ordered zero buckets before, between and after the data and for an empty selection.',
  source: javaSource('DateHistogramIT', 'testSingleValueFieldWithExtendedBounds',
    'One deterministic valid-bounds sample replaces the randomized Java fixture. A supplemental empty-selection request applies the same bounds and expects five zero buckets.'),
});

function observation(response, name) {
  return response.aggregations?.[name]?.buckets ?? [];
}

const termsBasic = aggregationCase({
  index: 'compat-agg-terms-basic',
  documents: ['abc', 'abc', 'bcd'].map((str) => ({ str })),
  fields: { str: 'keyword' },
  checks: [{
    params: integerTotal,
    body: { size: 0, aggs: { str_terms: { terms: { field: 'str' } } } },
    project: (response) => ({
      total: response.hits?.total,
      buckets: observation(response, 'str_terms').map(({ key, doc_count, key_as_string }) =>
        ({ key, doc_count, hasKeyAsString: !yamlFalse(key_as_string) })),
    }),
    expected: { total: 3, buckets: [
      { key: 'abc', doc_count: 2, hasKeyAsString: false },
      { key: 'bcd', doc_count: 1, hasKeyAsString: false },
    ] },
  }],
  requirement: 'Basic keyword terms returns exact ordered keys, counts and total encoding.',
  source: yamlSource('terms', 'Basic test',
    'Original three documents, terms request and checks. Targets a dedicated index and adds a fixture filter instead of searching all test indices.'),
});

const orderedTerms = new Map([['val10', 1], ['val20', 3], ['val30', 2], ['val40', 0]]);
const orderChecks = [0, 1, 2].flatMap((minimum) => ['asc', 'desc'].map((direction) => {
  const eligible = [...orderedTerms].filter(([, count]) => count >= minimum);
  if (direction === 'desc') eligible.reverse();
  return {
    body: {
      size: 0, query: { term: { filter: false } },
      aggs: { terms: { terms: { field: 's_value', size: 2, shard_size: 500, min_doc_count: minimum, order: { _key: direction } } } },
    },
    project: ({ aggregations }) => ({
      sum_other_doc_count: aggregations?.terms?.sum_other_doc_count,
      buckets: aggregations?.terms?.buckets?.map((bucket) => pick(bucket, ['key', 'doc_count'])) ?? null,
    }),
    expected: {
      sum_other_doc_count: eligible.slice(2).reduce((sum, [, count]) => sum + count, 0),
      buckets: eligible.slice(0, 2).map(([key, doc_count]) => ({ key, doc_count })),
    },
  };
}));

const termsKeyOrder = aggregationCase({
  index: 'compat-agg-terms-order',
  documents: [...orderedTerms].flatMap(([s_value, count]) => [
    ...Array.from({ length: count }, () => ({ s_value, filter: false })),
    { s_value, filter: true },
  ]),
  fields: { s_value: 'keyword', filter: 'boolean' }, checks: orderChecks,
  requirement: 'Terms sort by key in both directions for minimum counts 0, 1 and 2, preserving omitted counts.',
  source: javaSource('terms/StringTermsIT', 'testOrderByKey',
    'A deterministic small fixture replaces random documents and distributed partial reduce. Document frequency differs from key order; filtered-out val40 remains for min_doc_count=0.'),
});

const maxTerms = aggregationCase({
  index: 'compat-agg-terms-nested',
  documents: [['sheep', 1], ['sheep', 3], ['cow', 7], ['pig', 1]].map(([str, number]) => ({ str, number })),
  fields: { str: 'keyword', number: 'long' },
  checks: [
    { size: 1, expected: [{ key: 'cow', doc_count: 1, max_number: 7 }] },
    { size: 3, expected: [
      { key: 'cow', doc_count: 1, max_number: 7 },
      { key: 'sheep', doc_count: 2, max_number: 3 },
      { key: 'pig', doc_count: 1, max_number: 1 },
    ] },
  ].map(({ size, expected }) => ({
    body: {
      size: 0,
      aggs: { str_terms: {
        terms: { size, shard_size: size, field: 'str', order: [{ max_number: 'desc' }] },
        aggs: { max_number: { max: { field: 'number' } } },
      } },
    },
    project: (response) => observation(response, 'str_terms').map(({ key, doc_count, max_number }) =>
      ({ key, doc_count, max_number: max_number?.value ?? null })),
    expected,
  })),
  requirement: 'A child maximum determines terms order, and each parent bucket retains its own metric.',
  source: yamlSource('terms', 'order by sub agg',
    'Original fixture and size-one request. A size-three control verifies all child maxima using the same source documents.'),
});

export const bucketCases = {
  'A1-AGG-DST': daylightSource,
  'A1-AGG-FIXED-TZ': timezoneFixed,
  'A1-AGG-EXTENDED-BOUNDS': bounded,
  'A2-AGG-TERMS-BASIC': termsBasic,
  'A2-AGG-TERMS-ORDER': termsKeyOrder,
  'A2-A3-AGG-TERMS-SUBAGG': maxTerms,
};
