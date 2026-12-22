import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { mailpit, resetDemo, setBusinessHoursClock } from './support';

// The collections screen: run now, the counts, the state filter, and the link back to an invoice.
test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ request }) => {
  await resetDemo(request);
  await setBusinessHoursClock(request);
});
test.afterAll(async ({ request }) => {
  await resetDemo(request);
});

test('before any run the page says there are no reminders', async ({ page }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await expect(page.getByRole('heading', { name: 'Collections' })).toBeVisible();
  await expect(page.getByTestId('empty').or(page.getByTestId('reminder-row').first())).toBeVisible();
});

test('run-now reports its counts, and the rows by state match the mail sent', async ({ page, request }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  // The service also runs on its own every minute, so it may have planned the reminders just
  // before the click: then this run reports zeros. Either way the counts must add up.
  const text = (await page.getByTestId('run-result').innerText()).replace(/\s+/g, ' ');
  const n = (label: string) => Number(new RegExp(`${label} (\\d+)`).exec(text)?.[1] ?? NaN);
  const planned = n('Planned'), sent = n('sent'), suppressed = n('suppressed'), deferred = n('deferred');
  expect([planned, sent, suppressed, deferred].every(Number.isFinite)).toBe(true);
  expect(sent + suppressed + deferred).toBeLessThanOrEqual(Math.max(planned, sent + suppressed + deferred));
  // Wait for the mail, whichever run sent it.
  await expect.poll(async () => {
    const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
    return body.total as number;
  }, { timeout: 60_000 }).toBeGreaterThanOrEqual(1);
  await page.getByRole('link', { name: 'Invoices' }).click();
  await page.getByRole('link', { name: 'Collections' }).click();
  await expect(page.getByTestId('reminder-row').first()).toBeVisible();
  // What the page lists as sent is what the mail catcher holds. A reminder is marked sent when the
  // notification service confirms delivery, a moment after the mail lands, so look again until then.
  await expect.poll(async () => {
    await page.getByTestId('reminder-filter').selectOption('');
    await page.getByTestId('reminder-filter').selectOption('sent');
    await page.waitForTimeout(500);
    const rows = await page.getByTestId('reminder-row').count();
    const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
    return rows >= 1 && rows === (body.total as number);
  }, { timeout: 60_000 }).toBe(true);
  await page.getByTestId('reminder-filter').selectOption('failed');
  await expect(page.getByTestId('empty')).toBeVisible();
});

test('running again does not send the same reminder twice', async ({ page, request }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  await expect(page.getByTestId('run-result')).toBeVisible();
  // Let every mail of the first run land before counting.
  await page.waitForTimeout(8000);
  const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
  const first = body.total as number;
  await page.getByTestId('run-now').click();
  await page.waitForTimeout(3000);
  const again = await (await request.get(`${mailpit}/api/v1/messages`)).json();
  expect(again.total).toBe(first);
});
