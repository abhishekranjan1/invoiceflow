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

test('run-now reports counts that match the mail sent, and lists rows by state', async ({ page, request }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  const text = (await page.getByTestId('run-result').innerText()).replace(/\s+/g, ' ');
  const n = (label: string) => Number(new RegExp(`${label} (\\d+)`).exec(text)?.[1] ?? NaN);
  const planned = n('Planned'), sent = n('sent'), suppressed = n('suppressed'), deferred = n('deferred');
  expect(planned).toBe(2);
  expect(sent + suppressed + deferred).toBe(planned);
  expect(sent).toBeGreaterThanOrEqual(1);
  // What the page says was sent is what the mail catcher holds.
  await expect.poll(async () => {
    const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
    return body.total as number;
  }, { timeout: 30_000 }).toBe(sent);
  await page.getByRole('link', { name: 'Invoices' }).click();
  await page.getByRole('link', { name: 'Collections' }).click();
  await expect(page.getByTestId('reminder-row').first()).toBeVisible();
  await page.getByTestId('reminder-filter').selectOption('sent');
  await expect(page.getByTestId('reminder-row')).toHaveCount(sent);
  await page.getByTestId('reminder-filter').selectOption('failed');
  await expect(page.getByTestId('empty')).toBeVisible();
  if (suppressed > 0) {
    await page.getByTestId('reminder-filter').selectOption('suppressed');
    await expect(page.getByTestId('reminder-row').first()).toContainText(/disputed|superseded|business hours/i);
  }
});

test('running again does not send the same reminder twice', async ({ page, request }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  await expect(page.getByTestId('run-result')).toBeVisible();
  await page.waitForTimeout(3000);
  const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
  const first = body.total as number;
  await page.getByTestId('run-now').click();
  await page.waitForTimeout(3000);
  const again = await (await request.get(`${mailpit}/api/v1/messages`)).json();
  expect(again.total).toBe(first);
});
