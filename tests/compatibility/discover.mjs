import assert from 'node:assert/strict';
import { waitUntil } from './fixture.mjs';
import { describeBatchedSearch } from './kibana-search.mjs';

const searchTimeout = 30_000;
const hitsSelector = '[data-test-subj~="discoverQueryHits"]';
const idsSelector =
  '[data-test-subj~="docTable"] [data-grid-visible-row-index] [data-gridcell-column-id="event_id"] [data-datagrid-cellcontent]';

export const discoverSource =
  'https://github.com/elastic/kibana/blob/3544eac4694b201b2dfb2ece54b8d28c08389679/src/platform/test/functional/apps/discover/group1/_discover.ts';

function risonString(value) {
  return "'" + value.replace(/[!']/g, '!$&') + "'";
}

export function discoverURL(kibana, fixture, {
  interval = 'auto', columns = ['event_id'], timeField = '@timestamp', kql = '',
} = {}) {
  const url = new URL('/app/discover', kibana);
  const time = `(from:${risonString(fixture.start)},to:${risonString(fixture.end)})`;
  const view = `(dataViewId:${risonString(fixture.dataViewID)},type:dataView)`;
  const globalState = `(filters:!(),refreshInterval:(pause:!t,value:0),time:${time})`;
  const appState =
    `(columns:!(${columns.map(risonString).join(',')}),dataSource:${view},filters:!(),hideChart:!f,interval:${interval === 'auto' ? 'auto' : risonString(interval)},` +
    `query:(language:kuery,query:${risonString(kql)}),sort:!(!(${risonString(timeField)},desc)))`;
  url.hash = `/?_g=${encodeURIComponent(globalState)}&_a=${encodeURIComponent(appState)}`;
  return url.href;
}

export async function readResults(page) {
  const text = await page.locator(hitsSelector).allInnerTexts();
  const ids = (await page.locator(idsSelector).allInnerTexts()).map((id) => id.trim());
  const totalText = text[0]?.trim();
  const empty = await page.locator('[data-test-subj~="discoverNoResults"]').isVisible();
  const total = empty ? 0 : /^[\d,]+$/.test(totalText) ? Number(totalText.replaceAll(',', '')) : null;
  return { total, ids, totalText, empty };
}

export function recordSearches(page, { recordAggregations = false, recordHits = false } = {}) {
  const searches = [];
  const pending = new Map();
  page.on('request', (request) => {
    const url = new URL(request.url());
    if (request.method() === 'POST' && /\/internal\/(?:bsearch|search)(?:\/|$)/.test(url.pathname)) {
      const data = request.postData();
      let body = data;
      try {
        body = JSON.parse(data);
      } catch {
        // Keep the original payload when Kibana sends a non-JSON request.
      }
      const search = { path: url.pathname + url.search, body };
      searches.push(search);
      if (url.pathname === '/internal/bsearch') pending.set(request, search);
    }
  });
  page.on('response', async (response) => {
    const search = pending.get(response.request());
    if (!search) return;
    pending.delete(response.request());
    try {
      const batch = await describeBatchedSearch(response);
      search.errors = batch.responses?.flatMap(({ error }) => error ? [error] : []);
      if (recordAggregations) {
        search.aggregations = batch.responses?.flatMap(({ aggregations }) => aggregations ? [aggregations] : []);
      }
      if (recordHits) {
        search.ids = batch.responses?.flatMap(({ hits }) => hits?.hits?.map(({ _id }) => _id) ?? []);
      }
      search.completed = true;
    } catch (error) {
      search.readError = error.message;
    }
  });
  return searches;
}

// A small differential test based on the FTR query-bar flow and result-count assertion.
// The synthetic fixture supplies its own exact document expectations.
export async function discover({
  context, kibana, fixture,
  queries = [{ kql: fixture.kql, ids: fixture.expectedIDs }],
  searchOptions,
}) {
  const page = await context.newPage();
  const url = discoverURL(kibana, fixture);
  const searches = recordSearches(page, { recordHits: queries.some(({ documentIDs }) => documentIDs) });
  const unfilteredIDs = fixture.events
    .filter((event) => event['@timestamp'] >= fixture.start && event['@timestamp'] <= fixture.end)
    .sort((left, right) => right['@timestamp'].localeCompare(left['@timestamp']))
    .map((event) => event.event_id);
  const evidence = {
    url,
    stage: 'open',
    time: { from: fixture.start, to: fixture.end },
    searches,
    checks: [],
    unfilteredExpected: { total: unfilteredIDs.length, ids: unfilteredIDs },
  };
  try {
    await page.goto(url, { waitUntil: 'domcontentloaded' });
    const input = page.locator('[data-test-subj~="queryInput"]');
    evidence.inputPlaceholder = await input.getAttribute('placeholder');
    assert.match(evidence.inputPlaceholder ?? '', /\bKQL\b/);
    evidence.queryLanguage = 'kuery';
    evidence.stage = 'unfiltered';
    evidence.unfiltered = await waitForResults(page, evidence.unfilteredExpected, 'Empty KQL', searches, 0);
    evidence.stage = 'filtered';
    for (const query of queries) {
      const { kql, ids, backendError, uiError, clauses, documentIDs } = query;
      const expected = ids ? { total: ids.length, ids } : { backendError: backendError?.source, uiError: uiError?.source };
      const check = { kql, expected, firstRequest: searches.length };
      evidence.checks.push(check);
      const fresh = () => searches.slice(check.firstRequest);
      try {
        if (kql || await input.inputValue()) {
          await input.fill(kql);
          await input.press('Enter');
        } else {
          check.firstRequest = 0;
        }
        if (uiError || backendError) {
          check.actual = await waitForQueryError(page, query, fresh, searchOptions?.timeout);
        } else {
          check.actual = await waitForResults(page, expected, kql, searches, check.firstRequest, searchOptions);
          assert.ok(fresh().length > 0, 'Discover must issue a search for the query');
        }
        if (documentIDs) {
          check.expectedDocumentIDs = documentIDs;
          check.backendDocumentIDs = fresh().flatMap(({ ids }) => ids ?? []);
          assert.deepEqual(check.backendDocumentIDs, documentIDs, 'backend _id');
        }
        check.selectionStatus = 'passed';
      } catch (error) {
        check.selectionStatus = 'failed';
        check.selectionError = error.message;
        check.actual = await readResults(page);
      }
      if (clauses) {
        check.dsl = documentQueries(fresh());
        check.expectedClauses = clauses;
        try {
          assertClauses(check.dsl, clauses);
          check.dslStatus = 'passed';
        } catch (error) {
          check.dslStatus = 'failed';
          check.dslError = error.message;
        }
      }
      const failures = [check.selectionError, check.dslError].filter(Boolean);
      if (failures.length) check.error = failures.join('\n');
    }
    const failures = evidence.checks.filter(({ error }) => error);
    if (failures.length) {
      throw new Error(failures.map(({ kql, error }) => `${kql}: ${error}`).join('\n'));
    }
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    evidence.observedURL = page.url();
    await page.close();
  }
}

export function documentQueries(searches) {
  return searches.flatMap(({ body }) => Array.isArray(body?.batch) ? body.batch : [])
    .filter(({ options }) => options?.executionContext?.description === 'fetch documents')
    .map(({ request }) => request.params.body.query);
}

export async function readUnsupportedSortError(page, errors, field) {
  const reason = `Sorting by "${field}" is unsupported for log searches. Use the @timestamp sort in Discover.`;
  assert.ok(errors.some((error) => {
    const body = JSON.stringify(error);
    return body.includes('unsupported_feature') && body.includes(JSON.stringify(reason).slice(1, -1));
  }), JSON.stringify(errors));
  const visible = page.getByText(reason).filter({ visible: true }).first();
  await visible.waitFor({ timeout: 15_000 });
  return visible.innerText();
}

function assertClauses(queries, expected = []) {
  const clauses = queries.flatMap(collectClauses);
  for (const clause of expected) {
    assert.ok(clauses.some((actual) => JSON.stringify(clause) === JSON.stringify(actual)),
      `missing DSL clause ${JSON.stringify(clause)} in ${JSON.stringify(queries)}`);
  }
}

function collectClauses(query) {
  if (!query || typeof query !== 'object') return [];
  const direct = Object.entries(query).flatMap(([operator, fields]) => {
    if (operator === 'bool' && Array.isArray(fields.should) && Object.hasOwn(fields, 'minimum_should_match')) {
      return [[operator, 'minimum_should_match', fields.minimum_should_match, fields.should.length]];
    }
    if (operator === 'exists') return [[operator, fields.field]];
    if (operator === 'nested') return [[operator, fields.path]];
    if (operator === 'query_string') return [[operator, fields.query, fields.fields ?? []]];
    if (operator === 'multi_match') return [[operator, fields.query, fields.type]];
    if (operator === 'range') {
      return Object.entries(fields).flatMap(([field, bounds]) => Object.entries(bounds)
        .filter(([bound]) => ['gt', 'gte', 'lt', 'lte'].includes(bound))
        .map(([bound, value]) => [operator, field, bound, value]));
    }
    if (!['term', 'match', 'match_phrase', 'wildcard'].includes(operator)) return [];
    return Object.entries(fields).map(([field, value]) => [operator, field, value?.value ?? value]);
  });
  return direct.concat(Object.values(query).flatMap(collectClauses));
}

async function waitForQueryError(page, { kql, backendError, uiError }, fresh, timeout = searchTimeout) {
  return waitUntil(`Discover error for ${JSON.stringify(kql)}`, timeout, async () => {
    const errors = fresh().flatMap(({ errors }) => errors ?? []);
    const info = await page.locator(
      '[data-test-subj~="discoverErrorCalloutTitle"], [data-test-subj~="discoverErrorCalloutMessage"]',
    ).allInnerTexts();
    if (uiError) {
      assert.deepEqual(documentQueries(fresh()), [], 'client syntax rejection must not dispatch a document query');
      assert.match(info.join('\n'), uiError);
    } else {
      assert.ok(errors.some((error) => backendError.test(JSON.stringify(error))),
        `expected backend error ${backendError}, got ${JSON.stringify(errors)}`);
    }
    return { ui: info, backend: errors };
  });
}

export function discoverComposition(options) {
  return discover({
    ...options,
    queries: [
      { kql: '(foo or bar) and baz', ids: ['event-2'] },
      { kql: 'foo or bar and baz or qux', ids: ['event-3', 'event-1', 'event-2'] },
      { kql: 'foo:((bar or baz) and not qux)', ids: ['event-3', 'event-2'] },
    ],
  });
}

export async function waitForResults(page, expected, label, searches, firstRequest, {
  timeout = searchTimeout, requireCompletedSearch = false,
} = {}) {
  const outcome = await waitUntil(`Discover results for ${JSON.stringify(label)}`, timeout, async () => {
    const fresh = searches.slice(firstRequest);
    const error = fresh.find(({ errors }) => errors?.length)?.errors[0];
    if (error) {
      return { error: error.attributes?.error?.reason ?? error.message };
    }
    if (requireCompletedSearch) {
      assert.ok(fresh.some(({ completed }) => completed), 'expected a new completed Kibana search');
    }
    const { total, ids } = await readResults(page);
    assert.deepEqual({ total, ids }, expected);
    return { total, ids };
  });
  if (outcome.error) throw new Error(outcome.error);
  return outcome;
}
