import assert from 'node:assert/strict';
import { discoverURL, readResults, recordSearches, waitForResults } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);

export async function discoverBreakdown({ context, kibana, fixture, fieldCaps }) {
  const page = await context.newPage();
  const searches = recordSearches(page, { recordAggregations: true });
  const evidence = { url: discoverURL(kibana, fixture), searches, fieldCaps, stage: 'open' };
  const ids = fixture.events.map(({ event_id }) => event_id).reverse();
  try {
    await page.goto(evidence.url, { waitUntil: 'domcontentloaded' });
    await waitUntil('unfiltered breakdown fixture', 30_000, async () => {
      const initial = await readResults(page);
      assert.equal(initial.total, 10);
      assert.ok(initial.ids.length >= 2);
      assert.deepEqual(initial.ids, ids.slice(0, initial.ids.length));
    });
    evidence.stage = 'choose breakdown';
    await subject(page, 'unifiedHistogramBreakdownSelectorButton').click();
    await subject(page, 'unifiedHistogramBreakdownSelectorSelectorSearch').fill('extension.raw');
    await subject(page, 'unifiedHistogramBreakdownSelectorSelectable').locator('.euiSelectableListItem[value="extension.raw"]').click();
    try {
      await waitUntil('upstream Discover histogram legend order', 15_000, async () => {
        evidence.legend = await subject(page, 'unifiedHistogramChart').locator('.echLegendItem__label').allInnerTexts();
        assert.deepEqual(evidence.legend, ['jpg', 'css', 'png', 'Other']);
      });
    } catch (error) {
      evidence.legendError = error.message;
      if (!evidence.legend?.includes('png')) throw error;
    }
    evidence.stage = 'filter to png from legend';
    const firstRequest = searches.length;
    await subject(page, 'legend-png').click();
    await subject(page, 'legend-png-filterIn').click();
    evidence.filtered = await waitForResults(page, { total: 2, ids: ['breakdown-9', 'breakdown-8'] },
      'png legend filter', searches, firstRequest, { requireCompletedSearch: true });
    const pill = subject(page, 'filter-key-extension.raw');
    await waitUntil('png filter pill', 10_000, async () => {
      evidence.filter = await pill.innerText({ timeout: 1000 });
      assert.match(evidence.filter, /png/);
    });
    if (evidence.legendError) assert.fail(evidence.legendError);
    return evidence;
  } catch (error) {
    evidence.actual = await readResults(page).catch(() => null);
    error.evidence = evidence;
    throw error;
  } finally {
    await page.close();
  }
}
