import assert from 'node:assert/strict';
import { isDeepStrictEqual } from 'node:util';
import { waitUntil } from './fixture.mjs';
import { discoverURL, documentQueries, readResults, recordSearches, waitForResults } from './discover.mjs';

const bootstrap = 'Bootstrap broker localhost:9092';
const oom = 'container terminated reason=OOMKilled';
const tag = 'compat-discover-filter-editor';
const messages = [
  ['bootstrap-reordered', 'WARN broker Bootstrap localhost:9092 disconnected after retries=3'],
  ['bootstrap-other-port', '[Producer clientId=producer-4] Bootstrap broker localhost:9093 disconnected after retries=3'],
  ['other', 'INFO completed worker lease renewal cluster=eu-west attempt=2'],
  ['oom', 'WARN container terminated reason=OOMKilled exit=137 workload=worker', 'Exit status collected from worker node'],
  ['bootstrap', '[Producer clientId=producer-3] Bootstrap broker localhost:9092 (id: -1 rack: null) disconnected', 'Broker connection could not be established'],
];

export const filterEditorFixture = {
  index: 'logs',
  tag,
  dataViewID: tag,
  start: '2026-02-22T00:00:00.000Z',
  end: '2026-02-22T00:01:00.000Z',
  baseFieldTypes: { '@timestamp': 'date', event_id: 'keyword', fixture: 'keyword' },
  extraFieldTypes: { _msg: 'text', details: { type: 'text', fields: { keyword: { type: 'keyword' } } } },
  portableFieldTypes: ['_msg'],
  events: messages.map(([event_id, _msg, details], index) => ({
    '@timestamp': `2026-02-22T00:00:0${index + 1}.000Z`,
    event_id, _msg, fixture: tag, ...(details && { details }),
  })),
};

const allIDs = messages.map(([id]) => id).reverse();
const except = (...ids) => allIDs.filter((id) => !ids.includes(id));
const checks = [
  ['is', '_msg', bootstrap, ['bootstrap']],
  ['is one of', '_msg', [bootstrap], ['bootstrap']],
  ['is one of', '_msg', [bootstrap, oom], ['bootstrap', 'oom']],
  ['is not', '_msg', bootstrap, except('bootstrap')],
  ['is not one of', '_msg', [bootstrap], except('bootstrap')],
  ['is not one of', '_msg', [bootstrap, oom], except('bootstrap', 'oom')],
  ['exists', '_msg', undefined, allIDs],
  ['does not exist', '_msg', undefined, []],
  ['exists', 'details', undefined, ['bootstrap', 'oom']],
  ['does not exist', 'details', undefined, except('bootstrap', 'oom')],
  ['is not', 'details.keyword', messages.at(-1)[2], except('bootstrap')],
  ['is', 'details', 'Broker connection', ['bootstrap']],
  ['is', 'details.keyword', 'Broker connection', []],
];
const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const resultOptions = { requireCompletedSearch: true, timeout: 12_000 };

async function chooseOption(page, editor, name, label) {
  const input = subject(subject(editor, name), 'comboBoxSearchInput');
  await input.fill(label);
  if (await input.getAttribute('aria-expanded') === 'false') await input.press('ArrowDown');
  await page.locator(`.euiFilterSelectItem[title="${label}"]`).click();
}

export async function addFilter(page, { operator, field, values }, beforeSave) {
  await subject(page, 'addFilter').click();
  const editor = subject(page, 'addFilterPopover');
  await chooseOption(page, editor, 'filterFieldSuggestionList', field);
  await chooseOption(page, editor, 'filterOperatorList', operator);
  if (values !== undefined) {
    const params = subject(editor, 'filterParams');
    const input = params.locator('input');
    if (Array.isArray(values)) {
      for (const value of values) {
        const selected = subject(params, 'euiComboBoxPill').getByText(value, { exact: true });
        await input.fill(value);
        await waitUntil('select filter value ' + value, 8_000, async () => {
          if (await selected.isVisible()) return;
          if (await input.inputValue() !== value) await input.fill(value);
          await input.press('Enter');
          await selected.waitFor({ state: 'visible', timeout: 500 });
        });
      }
    } else {
      await input.fill(values);
    }
  }
  await beforeSave?.();
  await subject(editor, 'saveFilter').click();
  await editor.waitFor({ state: 'hidden' });
}

export async function clearFilters(page, searches, ids = allIDs) {
  const firstRequest = searches.length;
  await subject(page, 'showQueryBarMenu').click();
  await subject(page, 'filter-sets-removeAllFilters').click();
  await waitForResults(page, { ids, total: ids.length }, 'reset filters', searches, firstRequest, resultOptions);
}

function assertFilterDSL({ operator, field, values, dsl }) {
  const phrase = (value) => ({ match_phrase: { [field]: value } });
  const clause = values === undefined ? { exists: { field } }
    : Array.isArray(values) ? { bool: { should: values.map(phrase), minimum_should_match: 1 } }
      : phrase(values);
  const branch = operator.includes('not') ? 'must_not' : 'filter';
  assert.ok(dsl.some(({ bool }) => bool?.[branch]?.some((actual) => isDeepStrictEqual(actual, clause))),
    `expected ${branch} clause ${JSON.stringify(clause)} in ${JSON.stringify(dsl)}`);
}

export async function discoverFilterEditor({ context, kibana, fixture, fieldCaps }) {
  const page = await context.newPage();
  const url = discoverURL(kibana, fixture);
  const searches = recordSearches(page);
  const evidence = { url, fieldCaps, searches, checks: [] };
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    await waitForResults(page, { ids: allIDs, total: allIDs.length }, 'unfiltered', searches, 0, resultOptions);
    for (const [operator, field, values, ids] of checks) {
      const check = { operator, field, values, expected: { ids, total: ids.length } };
      evidence.checks.push(check);
      const firstRequest = searches.length;
      await addFilter(page, check);
      try {
        check.actual = await waitForResults(page, check.expected, `${field} ${operator}`, searches, firstRequest, resultOptions);
      } catch (error) {
        check.error = error.message;
        check.actual = await readResults(page);
      }
      check.dsl = documentQueries(searches.slice(firstRequest));
      assertFilterDSL(check);
      await clearFilters(page, searches);
    }
    const failures = evidence.checks.filter(({ error }) => error);
    assert.equal(failures.length, 0, failures.map(({ operator, field, error }) => `${field} ${operator}: ${error}`).join('\n'));
    assert.equal(fieldCaps._msg.text?.searchable, true, 'Kibana must receive searchable text for _msg');
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
