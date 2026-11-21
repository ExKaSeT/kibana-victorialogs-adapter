import assert from 'node:assert/strict';
import { discoverURL, readResults, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';
import { setAbsoluteTimeRange } from './kibana-time.mjs';

const subject = (page, name) => page.locator(`[data-test-subj~="${name}"]`);
const stamp = (seconds) => `2026-01-03T00:00:${seconds}.000Z`;
const from = stamp(10);
const to = stamp(20);
const bounded = ['last-boundary', 'middle', 'first-boundary'];

const query = (start, end) => `@timestamp >= "${start}" and @timestamp <= "${end}"`;

function containsBounds(batch, bounds) {
  const counts = new Map();
  for (const bound of bounds) counts.set(bound, (counts.get(bound) ?? 0) + 1);
  return batch?.some(({ request }) => {
    const payload = JSON.stringify(request?.params?.body?.query) ?? '';
    return [...counts].every(([bound, count]) => payload.split(bound).length > count);
  });
}

async function checkStep(page, searches, check, action, matchWindow = () => true) {
  const firstRequest = searches.length;
  check.firstRequest = firstRequest;
  await action();
  try {
    await waitUntil(`Kibana search for ${check.name}`, 20_000, async () => {
      const relevant = searches.slice(firstRequest).some(({ body, completed }) =>
        completed && containsBounds(body?.batch, check.bounds) && matchWindow(body.batch));
      assert.ok(relevant, 'expected a completed search with the requested bounds');
    });
    check.actual = await waitForResults(page, check.expected, check.name, searches, firstRequest);
  } catch (error) {
    check.actual = await readResults(page);
    check.error = error.message;
  }
}

export async function discoverTime({ context, kibana, fixture }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const evidence = { url: discoverURL(kibana, fixture), time: { from, to }, searches, checks: [] };
  try {
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await waitForResults(page, {
      total: 5, ids: ['after', ...bounded, 'before'],
    }, 'initial range', searches, 0);
    const picker = { name: 'picker only', bounds: [from, to], expected: { total: 3, ids: bounded } };
    evidence.checks.push(picker);
    await checkStep(page, searches, picker, () => setAbsoluteTimeRange(page, { from, to }));
    const input = subject(page, 'queryInput');
    const scenarios = [
      ['coincident', from, to, bounded],
      ['overlap', stamp(15), stamp(21), ['last-boundary', 'middle']],
      ['disjoint', stamp(21), stamp(25), []],
    ];
    for (const [name, start, end, ids] of scenarios) {
      const kql = query(start, end);
      const check = { name, kql, bounds: [from, to, start, end], expected: { total: ids.length, ids } };
      evidence.checks.push(check);
      await checkStep(page, searches, check, async () => {
        await input.fill(kql);
        await input.press('Enter');
      });
    }
    const failures = evidence.checks.filter(({ error }) => error);
    assert.equal(failures.length, 0, failures.map(({ name, error }) => `${name}: ${error}`).join('\n'));
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}

export async function discoverRelativeTime({ context, kibana, fixture }) {
  const page = await context.newPage();
  const searches = recordSearches(page);
  const fixtureFilter = `fixture: "${fixture.tag}"`;
  const evidence = {
    url: discoverURL(kibana, fixture, { kql: fixtureFilter }), formula: { from: 'now-15m', to: 'now' },
    events: fixture.events, searches, checks: [],
  };
  function matchRelativeWindow(check, earliest, batch) {
    for (const { request } of batch) {
      const filters = request?.params?.body?.query?.bool?.filter ?? [];
      for (const filter of filters) {
        const range = filter.range?.['@timestamp'];
        if (!range) continue;
        const to = Date.parse(range.lte);
        const from = Date.parse(range.gte);
        if (to < earliest - 1000 || to > Date.now() + 1000 || to - from !== 15 * 60_000) continue;
        check.absolute = { from: range.gte, to: range.lte };
        return true;
      }
    }
    return false;
  }
  const ids = (...suffixes) => suffixes.map((suffix) => `${fixture.tag}-${suffix}`);
  try {
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await waitForResults(page, {
      total: 4, ids: ids('newer', 'inside', 'early', 'older'),
    }, 'initial range', searches, 0);
    const picker = {
      name: 'Last 15 minutes', bounds: [], expected: { total: 2, ids: ids('inside', 'early') },
    };
    evidence.checks.push(picker);
    const pickerStarted = Date.now();
    await checkStep(page, searches, picker, async () => {
      await subject(page, 'superDatePickerToggleQuickMenuButton').click();
      await page.getByRole('button', { name: 'Last 15 minutes', exact: true }).click();
      await waitUntil('relative time in Discover URL', 10_000, async () => {
        const state = decodeURIComponent(page.url());
        assert.ok(state.includes('from:now-15m') && state.includes('to:now'), state);
        evidence.relativeURL = page.url();
      });
    }, (batch) => matchRelativeWindow(picker, pickerStarted, batch));
    const { kqlFrom, kqlTo } = fixture;
    const kql = `${fixtureFilter} and ${query(kqlFrom, kqlTo)}`;
    const intersection = {
      name: 'relative picker and absolute KQL', kql, bounds: [kqlFrom, kqlTo],
      expected: { total: 1, ids: ids('inside') },
    };
    evidence.checks.push(intersection);
    const intersectionStarted = picker.absolute ? Date.parse(picker.absolute.to) : pickerStarted;
    await checkStep(page, searches, intersection, async () => {
      const input = subject(page, 'queryInput');
      await input.fill(kql);
      await input.press('Enter');
    }, (batch) => matchRelativeWindow(intersection, intersectionStarted, batch));
    const failures = evidence.checks.filter(({ error }) => error);
    assert.deepEqual(failures.map(({ name, error }) => `${name}: ${error}`), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
