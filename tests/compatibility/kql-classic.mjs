import assert from 'node:assert/strict';
import { discover, discoverSource } from './discover.mjs';
import { prepareMappedUI, prepareUI, request } from './fixture.mjs';
import { candidateKqlIDs, upstreamKql } from './kql-corpus.mjs';

function expectedClauses(fileNumber, expression, fields) {
  if (fileNumber === '10' && expression && !expression.includes(':')) {
    if (expression === '*') return [['query_string', '*', []]];
    if (expression === '"foo bar"') return [['multi_match', 'foo bar', 'phrase']];
    return [['multi_match', expression.replace(/^\((.+)\)$/, '$1'), 'best_fields']];
  }
  const range = /^(\w+) (>=?|<=?) (.+)$/.exec(expression);
  if (range) {
    const operators = { '>': 'gt', '>=': 'gte', '<': 'lt', '<=': 'lte' };
    return [['range', range[1], operators[range[2]], range[3]]];
  }
  if (fileNumber === '40') {
    const field = expression.split(':')[0];
    const matching = field === '*_field' ? Object.keys(fields) : [field === 'text_*' ? 'text_field' : field];
    return matching.map((field) => ['exists', field]);
  }
  return {
    'text_field: Bar': [['match', 'text_field', 'Bar']],
    'text_field: "foo bar"': [['match_phrase', 'text_field', 'foo bar']],
    'text_field: bar*': [['query_string', 'bar*', ['text_field']]],
    'keyword_field: "foo bar"': [['term', 'keyword_field', 'foo bar']],
    '_id:doc-1': [['match', '_id', 'doc-1']],
  }[expression];
}

export function classicKqlCase(fileNumber, expressions) {
  const { file, mappings, documents, cases } = upstreamKql.find(({ file }) => file.startsWith(fileNumber));
  const tag = `compat-classic-kql-${fileNumber}`;
  const prepareFixture = fileNumber === '20' || fileNumber === '30' ? prepareMappedUI : prepareUI;
  const timestamp = (seconds) => `2026-02-0${Number(fileNumber) / 10}T00:00:${seconds}.000Z`;
  const extraFieldTypes = { ...mappings };
  if (fileNumber === '40') extraFieldTypes.another_field = 'keyword';
  const events = documents.map(([id, source], i) => ({
    ...source, '@timestamp': timestamp(`0${i + 1}`), event_id: id, fixture: tag,
  }));
  const allIDs = events.map(({ event_id }) => event_id).reverse();
  const upstreamChecks = cases.flatMap(({ checks }) => checks);
  const selected = expressions ?? [...new Set(upstreamChecks.map(([{ query }]) => query))];
  const queries = selected.map((expression) => {
    const entry = upstreamChecks.find(([{ query }]) => query === expression);
    assert.ok(entry, `No pinned upstream request for ${expression}`);
    const [, expected] = entry;
    const clauses = expectedClauses(fileNumber, expression, extraFieldTypes);
    if (expected['error.type']) {
      const backendError = expected['error.root_cause.0.type'] === 'parse_exception'
        ? /parse_exception.*failed to parse date field/i
        : /(?:query_shard_exception|number_format_exception).*For input string/i;
      return { kql: expression, backendError, clauses };
    }
    const total = expected['hits.total'];
    const ids = total === 1 ? [expected['hits.hits.0._id']] : total === 0 ? [] : allIDs;
    assert.equal(ids.length, total, `Unexpected upstream assertion for ${expression}`);
    assert.ok(ids.every((id) => allIDs.includes(id)), `Missing upstream hit ID for ${expression}`);
    return { kql: expression, ids, clauses, ...(expression === '_id:doc-1' && { documentIDs: ['doc-1'] }) };
  });
  return {
    requirement: `Compare exact Classic Discover totals and event IDs for KQL expressions from ${file}.`,
    source: {
      url: discoverSource,
      fixtureSource: `https://github.com/elastic/elasticsearch/blob/104cb8651ae63460f8147c582dcdbf5c38451712/x-pack/plugin/kql/src/yamlRestTest/resources/rest-api-spec/test/kql/${file}`,
      variant: 'ported',
      note: 'Distinct upstream expressions and source values run through the Classic KQL bar. Added a time window and sortable event IDs. VictoriaLogs exposes its actual field capabilities. Ordered IDs follow the fixture timestamps.',
    },
    dataset: {
      index: tag, tag, dataViewID: tag, events, start: timestamp('00'), end: timestamp('05'),
      baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
      extraFieldTypes, portableNumericFields: ['integer_field', 'double_field'],
      portableFieldTypes: ['text_field', 'date_field'],
      documentIDs: queries.some(({ documentIDs }) => documentIDs),
    },
    prepare: async (backend, kibana, victorialogs, data) => {
      const fieldCaps = await prepareFixture(backend, kibana, victorialogs, data);
      await request(backend, `/${data.index}/_settings`, {
        method: 'PUT', body: { 'index.query.default_field': Object.keys(extraFieldTypes) },
      });
      return fieldCaps;
    },
    load: async () => async (options) => {
      try {
        const standQueries = options.stand === 'candidate' ? queries.map((query) => ({
          ...query, ids: candidateKqlIDs[fileNumber]?.[query.kql] ?? query.ids,
        })) : queries;
        const observation = await discover({
          ...options, queries: standQueries, searchOptions: { timeout: 10_000, requireCompletedSearch: true },
        });
        return { ...observation, fieldCaps: options.fieldCaps };
      } catch (error) {
        error.evidence = { ...error.evidence, fieldCaps: options.fieldCaps };
        throw error;
      }
    },
  };
}
