import { execFileSync } from 'node:child_process';
import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice, resetDemo } from './support';

// Partial results: when the dispute service is down the invoice page still loads, the dispute
// panel says it is unavailable, and recovers on retry once the service is back. Needs docker.
const container = process.env.E2E_DISPUTE_CONTAINER ?? 'invoiceflow-dispute-1';
const docker = (...args: string[]) => execFileSync('docker', args, { stdio: 'pipe' }).toString();

test.describe.configure({ mode: 'serial' });
test.beforeAll(async ({ request }) => {
  await resetDemo(request);
});
test.afterEach(() => {
  // Always leave the service running, whatever the test did.
  try { docker('start', container); } catch { /* already running */ }
});

test('with the dispute service down the invoice still shows; the panel recovers on retry', async ({ page }) => {
  test.setTimeout(120_000);
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Invoices' }).click();
  docker('stop', container);
  await page.getByTestId('invoice-row').filter({ hasText: 'INV-1042' }).getByRole('link', { name: 'INV-1042' }).click();
  await expect(page.getByTestId('invoice-header')).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId('total')).toBeVisible();
  await expect(page.getByTestId('dispute-unavailable')).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId('reminder-timeline')).toBeVisible();
  docker('start', container);
  await expect.poll(() => docker('inspect', '-f', '{{.State.Health.Status}}', container).trim(), { timeout: 60_000 }).toBe('healthy');
  await page.getByRole('button', { name: /retry/i }).first().click();
  await expect(page.getByTestId('dispute-link')).toBeVisible({ timeout: 30_000 });
});

test('with the invoice service down the invoice page shows a problem with a request id', async ({ page }) => {
  test.setTimeout(120_000);
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Invoices' }).click();
  await expect(page.getByTestId('invoice-row').first()).toBeVisible();
  const invoice = process.env.E2E_INVOICE_CONTAINER ?? 'invoiceflow-invoice-1';
  docker('stop', invoice);
  try {
    await page.getByTestId('invoice-row').first().getByRole('link').first().click();
    await expect(page.getByTestId('problem')).toBeVisible({ timeout: 60_000 });
    await expect(page.getByTestId('problem-request-id')).toBeVisible();
  } finally {
    docker('start', invoice);
    await expect.poll(() => docker('inspect', '-f', '{{.State.Health.Status}}', invoice).trim(), { timeout: 60_000 }).toBe('healthy');
  }
});
