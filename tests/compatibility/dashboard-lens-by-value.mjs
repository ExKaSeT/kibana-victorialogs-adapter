import assert from 'node:assert/strict';
import { addLibraryPanel, importSavedObject, openPanelMenu } from './dashboard.mjs';
import { recordSearches } from './discover.mjs';
import { waitUntil } from './fixture.mjs';

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);

function lensMetric(fixture, title) {
  const layerId = 'compat-metric-layer';
  const accessor = 'compat-metric-max';
  const reference = (name) => ({ id: fixture.dataViewID, type: 'index-pattern', name });
  return {
    type: 'lens', id: 'compat-lens-by-value-metric', coreMigrationVersion: '8.0.0', migrationVersion: { lens: '7.14.0' },
    attributes: {
      title, visualizationType: 'lnsMetric',
      state: {
        datasourceStates: { indexpattern: { layers: { [layerId]: {
          columnOrder: [accessor], columns: { [accessor]: {
            dataType: 'number', isBucketed: false, label: 'Maximum of bytes', operationType: 'max',
            scale: 'ratio', sourceField: 'bytes',
          } },
        } } } },
        filters: [], query: { language: 'kuery', query: '' }, visualization: { accessor, layerId },
      },
    },
    references: [reference('indexpattern-datasource-current-indexpattern'), reference(`indexpattern-datasource-layer-${layerId}`)],
  };
}

async function checkCount(page, expected) {
  await waitUntil('Lens Dashboard panel count', 10_000, async () => {
    assert.equal(await subject(page, 'embeddablePanel').count(), expected);
  });
}

async function editVisualization(page, title, visualization, check) {
  await openPanelMenu(page, title);
  await subject(page, 'embeddablePanelAction-editPanel').click({ timeout: 10_000 });
  await subject(page, 'navigateToLensEditorLink').click({ timeout: 10_000 });
  await subject(page, 'lnsApp').waitFor({ state: 'visible', timeout: 15_000 });
  check.stage = 'change visualization';
  await subject(page, 'lnsChartSwitchPopover').click({ timeout: 10_000 });
  await subject(page, `lnsChartSwitchPopover_${visualization}`).click({ timeout: 10_000 });
  await subject(page, 'lnsApp_saveAndReturnButton').click({ timeout: 10_000 });
  await subject(page, 'dshDashboardViewport').waitFor({ state: 'visible', timeout: 15_000 });
  await subject(page, 'lnsApp').waitFor({ state: 'hidden', timeout: 10_000 });
}

export async function dashboardLensByValue({ context, kibana, fixture, fieldCaps }) {
  const title = 'Artistpreviouslyknownaslens';
  const time = `(time:(from:'${fixture.start}',to:'${fixture.end}'))`;
  const url = `${kibana}/app/dashboards#/create?_g=${encodeURIComponent(time)}`;
  const evidence = { url, title, fieldCaps, checks: [] };
  try {
    await importSavedObject(context.request, kibana, lensMetric(fixture, title));
    for (const visualization of ['treemap', 'pie']) {
      const page = await context.newPage();
      const check = { visualization, stage: 'add and clone', searches: recordSearches(page) };
      evidence.checks.push(check);
      try {
        await page.setViewportSize({ width: 1400, height: 1100 });
        await page.goto(url, { waitUntil: 'domcontentloaded' });
        await addLibraryPanel(page, { title, type: 'lens', rendered: subject(page, 'embeddablePanel') });
        await openPanelMenu(page, title);
        await subject(page, 'embeddablePanelAction-clonePanel').click({ timeout: 10_000 });
        await checkCount(page, 2);
        await openPanelMenu(page, title);
        await subject(page, 'embeddablePanelAction-deletePanel').click({ timeout: 10_000 });
        await checkCount(page, 1);
        check.before = await subject(page, 'embeddablePanel').count();
        check.stage = 'open Lens editor';
        await editVisualization(page, `${title} (copy)`, visualization, check);
        check.stage = 'verify edited panel';
        await checkCount(page, 1);
        check.after = await subject(page, 'embeddablePanel').count();
        if (visualization === 'pie') {
          await subject(page, 'partitionVisChart').waitFor({ state: 'visible', timeout: 15_000 });
          check.pieVisible = true;
        }
      } catch (error) {
        check.error = error.message;
        check.panelErrors = await subject(page, 'embeddableError').allInnerTexts();
        check.lensErrors = await page.getByText(/Field .* is of the wrong type/).allInnerTexts();
        const save = subject(page, 'lnsApp_saveAndReturnButton');
        if (await save.isVisible()) check.saveEnabled = await save.isEnabled();
      } finally {
        await page.close();
      }
    }
    assert.deepEqual(evidence.checks.filter(({ error }) => error).map(({ visualization, error }) => `${visualization}: ${error}`), []);
    return evidence;
  } catch (error) {
    error.evidence = evidence;
    throw error;
  }
}
