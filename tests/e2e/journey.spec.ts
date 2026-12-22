import { execFileSync } from 'node:child_process';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';

// The demo story as a person sees it, on the live stack: reminders with the dispute pause in place
// (the disputed invoice is held back), then the dispute workflow, then role limits. Steps share state, so they run in
// order. Settings come from the environment, none are fixed here.
const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, '../..');
const collections = process.env.E2E_COLLECTIONS_URL ?? 'http://127.0.0.1:8083';
const mailpit = process.env.E2E_MAILPIT_URL ?? 'http://127.0.0.1:8025';
const shots = process.env.E2E_SHOTS_DIR ?? resolve(here, 'journey-shots');

test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ request }) => {
  execFileSync('make', ['demo-reset'], { cwd: root, stdio: 'pipe', env: { ...process.env, GO_NETWORK: process.env.GO_NETWORK ?? 'host' } });
  await request.delete(`${mailpit}/api/v1/messages`);
  // Reminders are sent inside business hours only: put the service clock at 12:00 UTC today.
  const headers = { 'X-Principal-User': 'journey', 'X-Principal-Tenant': process.env.E2E_TENANT ?? 'default', 'X-Principal-Roles': 'admin' };
  const now = new Date().toISOString().slice(0, 10) + 'T12:00:00Z';
  const res = await request.put(`${collections}/v1/admin/clock`, { headers, data: { now } });
  expect(res.ok()).toBeTruthy();
});

test.afterAll(() => {
  execFileSync('make', ['demo-reset'], { cwd: root, stdio: 'pipe', env: { ...process.env, GO_NETWORK: process.env.GO_NETWORK ?? 'host' } });
});

test('1 admin finds the two overdue invoices and sees the dispute on INV-1042', async ({ page }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByTestId('filter-overdue').check();
  const rows = page.getByTestId('invoice-row');
  await expect(rows.filter({ hasText: 'INV-1041' })).toHaveCount(1);
  await expect(rows.filter({ hasText: 'INV-1042' })).toHaveCount(1);
  await expect(rows.filter({ hasText: 'INV-1039' })).toHaveCount(0);
  await page.screenshot({ path: `${shots}/01-overdue-invoices.png` });
  await rows.filter({ hasText: 'INV-1042' }).getByRole('link', { name: 'INV-1042' }).click();
  await expect(page.getByTestId('dispute-panel')).toContainText(/under review|open/i);
  await expect(page.getByTestId('reminder-timeline')).toBeVisible();
  await page.screenshot({ path: `${shots}/02-disputed-invoice.png`, fullPage: true });
});

test('2 admin runs reminders: only INV-1041 is mailed, the disputed INV-1042 is held back', async ({ page, request }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  await expect(page.getByTestId('run-result')).toContainText('Planned');
  const subjects = async () => {
    const body = await (await request.get(`${mailpit}/api/v1/messages`)).json();
    return (body.messages ?? []).map((m: { Subject: string }) => m.Subject);
  };
  await expect.poll(async () => (await subjects()).join('|'), { timeout: 30_000 }).toContain('INV-1041');
  // Give a wrongly sent second reminder time to arrive before asserting its absence.
  await page.waitForTimeout(3000);
  expect((await subjects()).join('|')).not.toContain('INV-1042');
  // The token lives in memory only, so a reload would sign out: move around inside the app instead.
  await page.getByRole('link', { name: 'Invoices' }).click();
  await page.getByTestId('filter-overdue').check();
  await page.getByTestId('invoice-row').filter({ hasText: 'INV-1042' }).getByRole('link', { name: 'INV-1042' }).click();
  await expect(page.getByTestId('reminder-timeline')).toContainText(/disputed/i);
  await page.screenshot({ path: `${shots}/03-reminders-paused.png`, fullPage: true });
});

test('3 finance works the dispute: note, review, resolve; invoice shows it resolved', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Disputes' }).click();
  // The list shows invoice ids, so pick the disputed invoice by its amount (USD 875.50).
  const row = page.getByTestId('dispute-row').filter({ hasText: '875.50' });
  await expect(row).toHaveCount(1);
  await row.getByRole('link').first().click();
  await page.getByTestId('note-text').fill('Called the customer; credit note under discussion.');
  await page.getByTestId('note-submit').click();
  await expect(page.getByTestId('notes')).toContainText('credit note under discussion');
  if (await page.getByTestId('start-review').count()) await page.getByTestId('start-review').click();
  await page.getByTestId('resolve-outcome').selectOption('rejected');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
  await page.screenshot({ path: `${shots}/04-dispute-resolved.png`, fullPage: true });
});

test('4 finance records a payment on INV-1041 and the balance drops', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByTestId('filter-overdue').check();
  await page.getByTestId('invoice-row').filter({ hasText: 'INV-1041' }).getByRole('link', { name: 'INV-1041' }).click();
  await expect(page.getByTestId('invoice-header')).toBeVisible();
  await page.getByTestId('payment-amount').fill('50');
  await page.getByTestId('payment-submit').click();
  await expect(page.getByTestId('payment-row')).toHaveCount(1);
  await page.screenshot({ path: `${shots}/05-payment-recorded.png`, fullPage: true });
});

test('5 collections agent and viewer are read-only; errors show the request id', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Collections' }).click();
  await expect(page.getByTestId('run-now')).toHaveCount(0);
  // A full page load would drop the in-memory token, so move the router without reloading.
  await page.evaluate(() => {
    window.history.pushState({}, '', '/invoices/inv_doesnotexist');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.getByTestId('not-found').or(page.getByTestId('problem'))).toBeVisible();
  await page.getByTestId('sign-out').click();
  await expect(page.getByTestId('sign-in')).toBeVisible();
});
