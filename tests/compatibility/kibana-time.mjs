import assert from 'node:assert/strict';
import { waitUntil } from './fixture.mjs';

const subject = (scope, name) => scope.locator(`[data-test-subj~="${name}"]`);
const dateFormat = new Intl.DateTimeFormat('en-US', {
  timeZone: 'UTC', month: 'short', day: 'numeric', year: 'numeric',
});

async function setDate(page, endpoint, value) {
  const toggle = subject(page, `superDatePicker${endpoint}DatePopoverButton`);
  await toggle.click();
  const label = endpoint === 'start' ? 'Start date: Absolute' : 'End date: Absolute';
  const tab = page.getByRole('tab', { name: label, exact: true });
  await tab.click();
  const panelID = await tab.getAttribute('aria-controls');
  const date = subject(page.locator(`[id="${panelID}"]`), 'superDatePickerAbsoluteDateInput');
  const display = `${dateFormat.format(new Date(value))} @ ${value.slice(11, 23)}`;
  await date.fill(display);
  await date.press('Enter');
  await waitUntil(`applied ${endpoint} date`, 10_000, async () => {
    assert.equal((await toggle.innerText()).trim(), display);
  });
  if (await tab.isVisible()) await toggle.click();
}

export async function setAbsoluteTimeRange(page, { from, to }) {
  const reveal = subject(page, 'superDatePickerShowDatesButton');
  if (await reveal.isVisible()) {
    await reveal.click();
    await subject(page, 'superDatePickerstartDatePopoverButton').click();
  }
  await setDate(page, 'end', to);
  await setDate(page, 'start', from);
  await page.locator('[data-test-subj~="superDatePickerApplyTimeButton"], [data-test-subj~="querySubmitButton"]')
    .filter({ visible: true }).first().click();
}
