import { isDeepStrictEqual } from 'node:util';

const core = 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test';
const searchApis = /^(?:search|msearch|field_caps|indices\.(?:get_mapping|resolve_index)|async_search\..*|scroll|clear_scroll)$/;
const kibanaFeatures = /(?:^|\/)(?:discover|dashboard(?:_elements)?|lens|kbn-es-query|unified_search|data_views|saved_objects|saved_queries|scout_search_sessions|search)(?:\/|$)/i;
const esFeatures = /(?:^|\/)(?:search|msearch|field_caps|async_search|aggregations|kql|esql)(?:\/|$)/;
const infrastructure = /(?:^|\/)(?:snapshot(?:s)?|replication|ilm|inference|fleet|ml|logstash|beats)(?:\/|$)/i;
const restProfile = 'classic';

export const requirements = {
  'K1–K6': { profile: restProfile, area: 'Discover', expected: ['KQL composition, field types, wildcards, ranges, presence and diagnostics'] },
  T1: { profile: restProfile, area: 'Discover', expected: ['time bounds, KQL intersection and histogram click'] },
  S1: { profile: restProfile, area: 'Discover', expected: ['ordered IDs, time precision and tie-breaking'] },
  PG1: { profile: restProfile, area: 'Discover', expected: ['exact totals', 'ordered IDs and sort keys', 'empty final page', 'invalid window diagnostics'] },
  PG2: { profile: restProfile, area: 'Discover', expected: ['local paging and server cursor continuation'] },
  'A1–A3': { profile: restProfile, area: 'Aggregations', expected: ['histogram, terms, metrics, subaggregations, pipeline and composite results'] },
  'P0-DASH-DISC': { profile: restProfile, area: 'Dashboard', expected: ['saved search results, filtering and opening the originating search'] },
  'SAVED-OBJECTS-RESTART': { profile: restProfile, area: 'Saved Objects', expected: ['objects, references and search results survive restart'] },
  'P0-ES-MULTI': { profile: restProfile, area: 'Search API', expected: ['exact per-item total and IDs', 'slot order'] },
  'P0-ES-FIELDS': { profile: restProfile, area: 'Data Views', expected: ['field types', 'field capabilities', 'index membership'] },
  'P0-ES-TIME': { profile: restProfile, area: 'Search API', expected: ['zero hits for contradictory date filters'] },
  'ASYNC-SEARCH': { profile: 'async-search', area: 'Search API', expected: ['partial state', 'running state', 'completion status', 'result'] },
  'TENANT-MSEARCH': { profile: 'multi-tenant', area: 'Search API', expected: ['exact per-item total and tenant event IDs'] },
};

const routeContracts = {
  search: { methods: ['GET', 'POST'], path: '/{index}/_search' },
  msearch: { methods: ['GET', 'POST'], path: '/{index}/_msearch' },
  field_caps: { methods: ['GET', 'POST'], path: '/{index}/_field_caps' },
  'indices.get_mapping': { methods: ['GET'], path: '/{index}/_mapping' },
  'indices.resolve_index': { methods: ['GET'], path: '/_resolve/index/{name}' },
  'async_search.submit': { methods: ['POST'], path: '/{index}/_async_search' },
  'async_search.get': { methods: ['GET'], path: '/_async_search/{id}' },
  'async_search.delete': { methods: ['DELETE'], path: '/_async_search/{id}' },
  scroll: { methods: ['GET', 'POST'], path: '/_search/scroll' },
  clear_scroll: { methods: ['DELETE'], path: '/_search/scroll' },
  'esql.query': { methods: ['POST'], path: '/_query' },
};

const pagination = [
  ['length', 'hits.hits', 1],
  ['match', 'hits.total', 3],
  ...[[172, [24, 172]], [42, [18, 42]], [1, [18, 1]]].flatMap(([id, sort]) => [
    ['match', 'hits.hits.0._index', 'test'],
    ['match', 'hits.hits.0._id', String(id)],
    ['match', 'hits.hits.0.sort', sort],
  ]),
  ['length', 'hits.hits', 0],
];

function matchesAssertion({ type, expected }, [kind, path, value]) {
  return type === kind && isDeepStrictEqual(expected, path === undefined ? value : { [path]: value });
}

const exactRules = [{
  file: `${core}/search/90_search_after.yml`,
  name: 'search with search_after parameter',
  requirement: 'PG1',
  analogue: 'P0-ES-PAGE',
  expectations: pagination,
  reason: 'Exact reference search_after fixture, four pages, total, lengths, IDs and sort tuples in search-after.mjs. The adapter rejects the age/id sort.',
}, {
  file: `${core}/msearch/10_basic.yml`,
  name: 'Basic multi-search',
  requirement: 'P0-ES-MULTI',
  analogue: 'P0-ES-MULTI',
  expectations: [
    ...[[0, 2], [1, 1], [2, 1], [4, 4]].map(([slot, total]) => ['match', `responses.${slot}.hits.total`, total]),
    ['match', 'responses.3.error.root_cause.0.type', 'index_not_found_exception'],
    ['match', 'responses.3.error.root_cause.0.reason', '/no.such.index/'],
    ['match', 'responses.3.error.root_cause.0.index', 'index_3'],
  ],
  reason: 'Port compares totals by slot and the original missing-index diagnostic in multi-fields.mjs.',
}, {
  file: `${core}/field_caps/10_basic.yml`,
  name: 'Get field caps with fields in body',
  requirement: 'P0-ES-FIELDS',
  analogue: 'P0-ES-FIELDS',
  expectations: [
    ['match', 'fields.text.text.searchable', true],
    ['match', 'fields.text.text.aggregatable', false],
    ['is_false', undefined, 'fields.keyword'],
  ],
  reason: 'The POST request and its three assertions are preserved in multi-fields.mjs.',
}];

export function potentiallyRelevant(project, file) {
  return (project === 'kibana' ? kibanaFeatures : esFeatures).test(file);
}

export function classify(project, file, entry, analogues) {
  const operations = entry.actions.filter(({ operation }) => operation).map((action) => ({
    ...action, contract: routeContracts[action.operation],
    ...(action.index !== undefined && { parameters: entry.steps[action.index].do[action.operation] }),
  }));
  const exact = exactRules.find((rule) => rule.file === file && rule.name === entry.name);
  const relevant = potentiallyRelevant(project, file) || operations.some(({ operation }) => searchApis.test(operation)) || analogues.length > 0;
  const reasonBase = { operations, relevant, candidateAnalogues: analogues };
  if (exact) {
    const analogue = analogues.find(({ id }) => id === exact.analogue);
    return {
      ...reasonBase,
      class: 'REQUIRED',
      profile: requirements[exact.requirement].profile,
      reason: { code: 'mapped_search_after', detail: exact.reason },
      requirements: [exact.requirement],
      assertions: entry.assertions.map((assertion) => ({
        ...assertion,
        requirement: exact.requirement,
        ...(analogue && exact.expectations.some((expected) => matchesAssertion(assertion, expected)) && { analogue: analogue.id }),
      })),
    };
  }
  if (/\/x-pack\/plugin\/kql\/.*\/yamlRestTest\//.test('/' + file)) {
    return { ...reasonBase, class: 'NOT_APPLICABLE', profile: 'classic',
      reason: { code: 'server_kql', detail: 'The Elasticsearch query.kql wire contract is reference-only in Classic. Its expressions can still inform Classic UI cases.' } };
  }
  if (operations.some(({ operation }) => /^(?:esql\.query|async_search\.)/.test(operation))) {
    const esql = operations.some(({ operation }) => operation === 'esql.query');
    return { ...reasonBase, class: 'OPTIONAL', profile: esql ? 'esql' : 'async-search',
      requirements: esql ? [] : ['ASYNC-SEARCH'],
      reason: { code: 'conditional_api', detail: 'Review command and assertions against the capabilities of the selected profile.' },
      review: 'profile_assertions_unmapped' };
  }
  if (!relevant && infrastructure.test(file)) {
    return { ...reasonBase, class: 'NOT_APPLICABLE',
      reason: { code: 'excluded_infrastructure', detail: 'The suite concerns an infrastructure feature outside the adapter target workflow.' } };
  }
  return { ...reasonBase, class: null,
    reason: { code: 'assertions_unclassified', detail: 'An assertion-level decision is still needed.' },
    review: 'assertions_unclassified' };
}
