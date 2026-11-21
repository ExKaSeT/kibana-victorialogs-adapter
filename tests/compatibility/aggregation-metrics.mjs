import { aggregationCase, integerTotal, yamlFalse, yamlSource } from './aggregation-fixture.mjs';

const average = aggregationCase({
  index: 'compat-agg-filtered-average',
  documents: [1, 51, 101, 151].map((value) => ({ int_field: value, double_field: value, string_field: 'foo' })),
  fields: { int_field: 'integer', double_field: 'double', string_field: 'keyword' },
  checks: [{
    params: integerTotal,
    body: {
      query: { constant_score: { filter: { range: { int_field: { gte: 50 } } } } },
      aggs: { the_int_avg: { avg: { field: 'int_field' } }, the_double_avg: { avg: { field: 'double_field' } } },
    },
    expected: { total: 3, hitCount: 3, intAverage: 101, doubleAverage: 101 },
    project: (response) => ({
      total: response.hits?.total,
      hitCount: response.hits?.hits?.length,
      intAverage: response.aggregations?.the_int_avg?.value,
      doubleAverage: response.aggregations?.the_double_avg?.value,
    }),
  }],
  requirement: 'Filtered integer and double averages both equal 101 over the three selected documents.',
  source: yamlSource('avg_metric', 'Filtered test', 'Uses the four source documents from test_1, preserving its mappings and assertions.'),
});

function dateAt(day, hour) {
  return `2022-01-0${day}T0${hour}:00:00`;
}

function timestampBuckets(response) {
  return response.aggregations?.['@timestamp']?.buckets;
}

const accumulate = aggregationCase({
  index: 'compat-agg-cumulative-sum',
  documents: [[1, 2, 1], [1, 2, 3], [1, 2, undefined, 4], [1, 5]].flatMap((users, day) =>
    users.flatMap((user, hour) => user === undefined ? [] : [{ '@timestamp': dateAt(day + 1, hour) + 'Z', user }])),
  fields: { user: 'long' },
  checks: [{
    body: {
      size: 0,
      aggs: { '@timestamp': {
        date_histogram: { field: '@timestamp', calendar_interval: 'day' },
        aggs: { distinct_users: { cardinality: { field: 'user' } }, users_sum: { cumulative_sum: { buckets_path: 'distinct_users' } } },
      } },
    },
    expected: {
      total: 11,
      buckets: [2, 3, 3, 2].map((cardinality, i) => ({
        date: dateAt(i + 1, 0) + '.000Z', doc_count: [3, 3, 3, 2][i], cardinality, cumulativeSum: [2, 5, 8, 10][i],
      })),
    },
    project: (response) => ({
      total: response.hits?.total?.value,
      buckets: timestampBuckets(response)?.map(({ key_as_string, doc_count, distinct_users, users_sum }) => ({
        date: key_as_string, doc_count, cardinality: distinct_users?.value, cumulativeSum: users_sum?.value,
      })) ?? null,
    }),
  }],
  requirement: 'Daily distinct-user counts produce cumulative totals 2, 5, 8 and 10 at the original bucket dates.',
  source: yamlSource('cumulative_sum', 'basic', 'Original 11 events. Adds explicit UTC suffix to source timestamps that implicitly use UTC.'),
});

const derivativeValues = [false, 1, -1, 3, 1, 4];
function derivativeValue(value, expected) {
  if (expected === false) return yamlFalse(value) ? false : value;
  return typeof value === 'number' && Math.abs(value - expected) <= 0.0005 ? expected : value ?? null;
}

const derivative = aggregationCase({
  index: 'compat-agg-derivative',
  documents: [1, 2, 1, 4, 5, 9].map((v, i) => ({ '@timestamp': dateAt(1, i) + 'Z', n: (i + 1) * 10, v })),
  fields: { n: 'long', v: 'long' },
  checks: [{
    body: {
      size: 0,
      aggs: { '@timestamp': {
        date_histogram: { field: '@timestamp', fixed_interval: '1h' },
        aggs: { v: { avg: { field: 'v' } }, d: { derivative: { buckets_path: 'v' } } },
      } },
    },
    expected: { total: 6, derivatives: derivativeValues },
    project: (response) => ({
      total: response.hits?.total?.value,
      derivatives: timestampBuckets(response)?.map(({ d }, i) => derivativeValue(d?.value, derivativeValues[i])) ?? null,
    }),
  }],
  requirement: 'Hourly average derivative satisfies the original first-bucket false check and the source tolerance for subsequent differences.',
  source: yamlSource('derivative', 'in date_histogram',
    'Original no-gaps fixture with explicit UTC suffix and close_to tolerance 0.0005.'),
});

const compositeSources = [{ long: { terms: { field: 'long' } } }, { kw: { terms: { field: 'keyword' } } }];
const firstPage = [
  { key: { long: 0, kw: 'bar' }, doc_count: 2 },
  { key: { long: 10, kw: 'foo' }, doc_count: 1 },
  { key: { long: 20, kw: 'foo' }, doc_count: 1 },
];
const secondPage = [
  { key: { long: 100, kw: 'bar' }, doc_count: 1 },
  { key: { long: 1000, kw: 'bar' }, doc_count: 1 },
];
const after = firstPage.at(-1).key;

function compositeCheck(options, buckets, cursorFrom) {
  return {
    params: integerTotal,
    body: { aggs: { test: { composite: { sources: compositeSources, ...options } } } },
    expected: { total: 6, buckets, ...(options.size === 3 && !cursorFrom && { after_key: after }) },
    project: (response) => ({
      total: response.hits?.total,
      buckets: response.aggregations?.test?.buckets?.map(({ key, doc_count }) => ({ key, doc_count })) ?? null,
      ...(options.size === 3 && !cursorFrom && { after_key: response.aggregations?.test?.after_key }),
    }),
    ...(cursorFrom && { cursorFrom }),
  };
}

const composite = aggregationCase({
  index: 'compat-agg-composite-after',
  documents: [
    { keyword: 'foo', long: [10, 20], geo_point: '37.2343,-115.8067' },
    { keyword: ['foo', 'bar'], geo_point: '41.12,-71.34' },
    { keyword: 'bar', long: [100, 0], geo_point: '90.0,0.0' },
    { keyword: 'bar', long: [1000, 0], geo_point: '41.12,-71.34' },
    { date: '2017-10-20T03:08:45' },
    { date: '2017-10-21T07:00:00' },
  ],
  fields: { keyword: 'keyword', long: 'long', geo_point: 'geo_point', date: 'date' },
  checks: [
    compositeCheck({ after }, secondPage),
    compositeCheck({ size: 3 }, firstPage),
    compositeCheck({ size: 3 }, secondPage, { request: 1, aggregation: 'test' }),
  ],
  requirement: 'Composite terms buckets preserve key types, counts and cursor traversal.',
  source: yamlSource('composite', 'Aggregate After',
    'Original six documents and fixed after request. A first-page and continuation control uses each backend’s actual cursor. VictoriaLogs stores source arrays as JSON strings.'),
});

export const metricCases = {
  'A3-AGG-AVG-FILTERED': average,
  'A3-AGG-CUMULATIVE-SUM': accumulate,
  'A3-AGG-DERIVATIVE': derivative,
  'A3-AGG-COMPOSITE-AFTER': composite,
};
