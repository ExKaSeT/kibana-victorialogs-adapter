import assert from 'node:assert/strict';
import { importSavedObject } from './dashboard.mjs';
import { recordSearches } from './discover.mjs';
import { dashboardPieFixture, waitUntil } from './fixture.mjs';

const title = 'PanelTimeRangeXY';
const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const badge = 'embeddablePanelBadge-CUSTOM_TIME_RANGE_BADGE';
const tag = 'compat-lens-panel-time';
const panelIndex = 'compat-time';
export const panelTimeFixture = {
  ...dashboardPieFixture, index: tag, tag, dataViewID: tag,
  start: '2026-01-22T00:00:00.000Z', end: '2026-01-23T00:00:00.000Z',
  extraFieldTypes: { bytes: 'long', ip: 'ip' }, portableFieldTypes: ['ip'],
  events: dashboardPieFixture.events.map((event, i) => ({
    ...event, event_id: `${tag}-${i + 1}`, fixture: tag, ip: `192.0.2.${i % 3 + 1}`,
    '@timestamp': `2026-01-22T12:00:0${i}.000Z`,
  })),
};

function lensXY(fixture) {
  const layerId = 'compat-time-layer';
  const ref = (name) => ({ type: 'index-pattern', id: fixture.dataViewID, name });
  return {
    id: 'compat-panel-time-xy', type: 'lens', coreMigrationVersion: '8.0.0', migrationVersion: { lens: '8.2.0' },
    attributes: {
      title, visualizationType: 'lnsXY', state: {
        datasourceStates: { indexpattern: { layers: { [layerId]: {
          columnOrder: ['split', 'time', 'average'], columns: {
            time: { dataType: 'date', isBucketed: true, label: '@timestamp', operationType: 'date_histogram',
              scale: 'interval', sourceField: '@timestamp', params: { interval: 'auto', includeEmptyRows: false } },
            average: { dataType: 'number', isBucketed: false, label: 'Average of bytes', operationType: 'average',
              scale: 'ratio', sourceField: 'bytes' },
            split: { dataType: 'ip', isBucketed: true, label: 'Top values of ip', operationType: 'terms',
              scale: 'ordinal', sourceField: 'ip', params: { size: 3, orderDirection: 'desc', orderBy: { type: 'column', columnId: 'average' } } },
          },
        } } } },
        filters: [], query: { language: 'kuery', query: '' }, visualization: {
          layers: [{ layerId, seriesType: 'bar_stacked', accessors: ['average'], splitAccessor: 'split', xAccessor: 'time' }],
          legend: { isVisible: true, position: 'right' }, preferredSeriesType: 'bar_stacked',
        },
      },
    },
    references: [ref('indexpattern-datasource-current-indexpattern'), ref(`indexpattern-datasource-layer-${layerId}`)],
  };
}

async function panelCount(page, expected) {
  await waitUntil('Dashboard panel count', 10_000, async () => {
    assert.equal(await subject(page, 'embeddablePanel').count(), expected);
  });
}

async function openOnlyPanelMenu(panel) {
  await panel.hover({ timeout: 10_000 });
  await subject(panel, 'embeddablePanelToggleMenuIcon').click({ timeout: 10_000 });
}

async function customizePeriod(page, enable) {
  if (enable) {
    await openOnlyPanelMenu(subject(page, 'dashboardPanel'));
    await subject(page, 'embeddablePanelAction-ACTION_CUSTOMIZE_PANEL').click({ timeout: 10_000 });
  } else {
    await subject(page, badge).click({ timeout: 10_000 });
  }
  const flyout = subject(page, 'customizePanel');
  await flyout.waitFor({ state: 'visible', timeout: 10_000 });
  const toggle = subject(flyout, 'customizePanelShowCustomTimeRange');
  if (await toggle.getAttribute('aria-checked') !== String(enable)) await toggle.click();
  await waitUntil('panel custom time toggle', 5_000, async () => {
    assert.equal(await toggle.getAttribute('aria-checked'), String(enable));
  });
  if (enable) {
    await subject(flyout, 'superDatePickerToggleQuickMenuButton').click();
    await page.locator('[data-test-subj="superDatePickerCommonlyUsed_Last_30 days"]').click({ timeout: 10_000 });
  }
  const notifications = subject(page, 'globalToastList');
  for (const close of (await subject(notifications, 'toastCloseButton').all()).reverse()) {
    if (await close.isVisible()) await close.click({ timeout: 5_000 });
  }
  const save = subject(flyout, 'saveCustomizePanelButton');
  await save.press('Enter', { timeout: 10_000 });
  await flyout.waitFor({ state: 'hidden', timeout: 10_000 });
}

async function ensureChartState(page, selector, check, name) {
  try {
    await subject(page, selector).waitFor({ state: 'visible', timeout: 10_000 });
    check[name] = true;
  } catch (error) {
    check[name] = false;
    check.errors.push(`${name}: ${error.message}`);
  }
}

async function enterEditMode(page) {
  const edit = subject(page, 'dashboardEditMode');
  await edit.or(subject(page, 'dashboardAddFromLibraryButton')).first().waitFor({ state: 'visible', timeout: 15_000 });
  if (await edit.isVisible()) await edit.click({ timeout: 10_000 });
}

async function createPanel(page, mode) {
  await enterEditMode(page);
  await panelCount(page, 1);
  if (mode === 'by reference') return;
  const original = page.locator(`#panel-${panelIndex}`);
  await openOnlyPanelMenu(original);
  await subject(page, 'embeddablePanelAction-clonePanel').click({ timeout: 10_000 });
  await panelCount(page, 2);
  await openOnlyPanelMenu(original);
  await subject(page, 'embeddablePanelAction-deletePanel').click({ timeout: 10_000 });
  await panelCount(page, 1);
}

async function createDashboard(request, kibana, mode) {
  const id = `compat-panel-time-${mode.replace(' ', '-')}-${Date.now()}`;
  const refName = 'panel_compat-time';
  const response = await request.post(`${kibana}/api/dashboards/dashboard/${id}`, {
    headers: { 'kbn-xsrf': 'compatibility', 'elastic-api-version': '1', 'x-elastic-internal-origin': 'kibana' },
    data: {
      attributes: {
        title: `Custom period ${mode} ${Date.now()}`,
        panels: [{ type: 'lens', panelIndex, panelRefName: refName, panelConfig: {}, gridData: { i: panelIndex, x: 0, y: 0, w: 36, h: 18 } }],
      },
      references: [{ type: 'lens', id: 'compat-panel-time-xy', name: `${panelIndex}:${refName}` }],
    },
  });
  assert.ok(response.ok(), `create Dashboard: HTTP ${response.status()} ${await response.text()}`);
  return id;
}

export async function dashboardPanelTime({ context, kibana, fixture, fieldCaps }) {
  const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
  const global = `_g=${encodeURIComponent(time)}`;
  const evidence = { fieldCaps, checks: [] };
  try {
    await importSavedObject(context.request, kibana, lensXY(fixture));
    for (const mode of ['by value', 'by reference']) {
      const page = await context.newPage();
      const check = { mode, stage: 'create panel', searches: recordSearches(page), errors: [] };
      evidence.checks.push(check);
      try {
        await page.setViewportSize({ width: 1400, height: 1100 });
        const dashboard = await createDashboard(context.request, kibana, mode);
        check.url = `${kibana}/app/dashboards#/view/${dashboard}?${global}`;
        await page.goto(check.url, { waitUntil: 'domcontentloaded' });
        await createPanel(page, mode);
        check.stage = 'custom window';
        await customizePeriod(page, true);
        await subject(page, badge).waitFor({ state: 'visible', timeout: 10_000 });
        check.badge = await subject(page, badge).innerText();
        await ensureChartState(page, 'emptyPlaceholder', check, 'empty');
        await panelCount(page, 1);
        await subject(page, 'dashboardQuickSaveMenuItem').click({ timeout: 10_000 });
        await subject(page, 'saveDashboardSuccess').waitFor({ state: 'visible', timeout: 10_000 });
        check.savedURL = page.url();
        await page.goto(check.url, { waitUntil: 'domcontentloaded' });
        await subject(page, badge).waitFor({ state: 'visible', timeout: 10_000 });
        check.badgeAfterReload = true;
        check.stage = 'restore dashboard window';
        await enterEditMode(page);
        await customizePeriod(page, false);
        await subject(page, badge).waitFor({ state: 'hidden', timeout: 10_000 });
        check.badgeRemoved = true;
        await ensureChartState(page, 'xyVisChart', check, 'restoredChart');
        await panelCount(page, 1);
      } catch (error) {
        check.errors.push(error.message);
      } finally {
        check.panelErrors = await page.getByText(/Field .* is of the wrong type/).allInnerTexts();
        await page.close();
      }
    }
    assert.deepEqual(evidence.checks.flatMap(({ mode, errors }) => errors.map((error) => `${mode}: ${error}`)), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  }
}
