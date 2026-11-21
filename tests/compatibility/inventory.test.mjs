import assert from 'node:assert/strict';
import test from 'node:test';
import { parseFile } from './inventory-formats.mjs';
import { classify } from './inventory-rules.mjs';
import { junitKey } from './inventory-junit.mjs';

test('REST YAML preserves order, setup and large integer assertions', () => {
  const file = 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/search/90_search_after.yml';
  const { setup, cases } = parseFile('rest-yaml', file, `
setup:
  - do: { indices.create: { index: test } }
---
"search with search_after parameter":
  - do: { search: { index: test } }
  - match: { hits.total: 3 }
  - match: { hits.hits.0.sort: [9007199254740999] }
`);
  const [entry] = cases;
  assert.equal(setup[0].do['indices.create'].index, 'test');
  assert.deepEqual(entry.assertions.map(({ index }) => index), [1, 2]);
  assert.deepEqual(entry.assertions[1].expected, { 'hits.hits.0.sort': [{ integer: '9007199254740999' }] });
  assert.equal(junitKey(file, 'rest-yaml', entry), 'yaml=search/90_search_after/search with search_after parameter');
  const decision = classify('elasticsearch', file, entry, [{ id: 'P0-ES-PAGE' }]);
  assert.equal(decision.class, 'REQUIRED');
  assert.deepEqual(decision.assertions.map(({ analogue }) => analogue), ['P0-ES-PAGE', undefined]);
  assert.ok(classify('elasticsearch', file, entry, []).assertions.every(({ analogue }) => analogue === undefined));
});

test('static discovery keeps inherited skips and distinct assertions for duplicate names', () => {
  const { cases, issues } = parseFile('scout', 'dashboard.spec.ts', `
import { spaceTest as test } from '@kbn/scout';
test.describe.skip('container', () => {
  test('duplicate name', () => expect(1).toBe(1));
  test('duplicate name', () => expect(2).toBe(2));
  test.each([[1], [2]])('parameter %s', value => expect(value).toBeDefined());
});
`);
  assert.deepEqual(cases.map(({ group }) => group), Array.from({ length: 3 }, () => ['container']));
  assert.notDeepEqual(cases[0].assertions, cases[1].assertions);
  assert.ok(cases.every(({ prerequisites }) => prerequisites.some(({ modifier }) => modifier === 'skip')));
  assert.equal(issues[0].reason, 'dynamic_or_parameterized_registration');
});

test('a REST API used only by setup supplies no assertion for the API contract', () => {
  const file = 'rest-api-spec/src/yamlRestTest/resources/rest-api-spec/test/snapshot/10_fixture.yml';
  const { cases } = parseFile('rest-yaml', file, `
setup:
  - do: { search: { index: test } }
---
"verify snapshot":
  - do: { snapshot.get: { repository: test } }
  - match: { snapshots.0.state: SUCCESS }
`);
  assert.equal(classify('elasticsearch', file, cases[0], []).class, 'NOT_APPLICABLE');
});
