import { execFileSync } from 'node:child_process';
import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice, resetDemo } from './support';

// Outages seen from the browser. Partial results: when the dispute service is down the invoice page still loads, the dispute
// panel says it is unavailable, and recovers on retry once the service is back. Needs docker.
const container = process.env.E2E_DISPUTE_CONTAINER ?? 'invoiceflow-dispute-1';
const postgres = process.env.E2E_POSTGRES_CONTAINER ?? 'invoiceflow-postgres-1';
const nats = process.env.E2E_NATS_CONTAINER ?? 'invoiceflow-nats-1';
const docker = (...args: string[]) => execFileSync('docker', args, { stdio: 'pipe' }).toString();

test.describe.configure({ mode: 'serial' });
test.beforeAll(async ({ request }) => {
  await resetDemo(request);
});
test.afterEach(() => {
  // Always leave everything running, whatever the test did.
  for (const c of [container, postgres, nats]) {
    try { docker('start', c); } catch { /* already running */ }
  }
});
const healthy = async (c: string) =>
  expect.poll(() => docker('inspect', '-f', '{{.State.Health.Status}}', c).trim(), { timeout: 90_000 }).toBe('healthy');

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

test('with the database down the page shows a problem and request id, and recovers after it returns', async ({ page }) => {
  test.setTimeout(240_000);
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Invoices' }).click();
  // An earlier outage may have left the gateway's circuit breaker open for its cool-down.
  await expect(async () => {
    if (await page.getByRole('button', { name: /try again|retry/i }).count()) await page.getByRole('button', { name: /try again|retry/i }).first().click();
    await expect(page.getByTestId('invoice-row').first()).toBeVisible({ timeout: 4000 });
  }).toPass({ timeout: 90_000 });
  docker('stop', postgres);
  await page.getByRole('link', { name: 'Customers' }).click();
  await expect(page.getByTestId('problem')).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId('problem-request-id')).toContainText(/^req_/);
  docker('start', postgres);
  await healthy(postgres);
  // The services reconnect on their own; the circuit breaker may need a moment to close.
  await expect(async () => {
    await page.getByRole('button', { name: /try again|retry/i }).first().click({ timeout: 2000 });
    await expect(page.getByRole('link', { name: 'Atlas Supply' })).toBeVisible({ timeout: 5000 });
  }).toPass({ timeout: 120_000 });
});

test('with the broker down a dispute can still be resolved; the credit lands once it returns', async ({ page }) => {
  test.setTimeout(300_000);
  requireRole('finance');
  await resetDemo(page.context().request);
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Disputes' }).click();
  await page.getByTestId('dispute-row').first().getByRole('link').first().click();
  docker('stop', nats);
  await page.getByTestId('resolve-outcome').selectOption('settled');
  await page.getByTestId('resolve-credit').fill('50');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
  await page.getByTestId('invoice-link').click();
  await expect(page.getByTestId('balance')).toContainText('875.50');
  await expect(page.getByTestId('credit-row')).toHaveCount(0);
  docker('start', nats);
  await healthy(nats);
  // Move around inside the app until the delayed event has arrived and the credit shows.
  await expect(async () => {
    await page.getByRole('link', { name: 'Disputes' }).click();
    await page.getByRole('link', { name: 'Invoices' }).click();
    await page.getByTestId('search-number').fill('INV-1042');
    await page.getByTestId('search-submit').click();
    await page.getByTestId('invoice-row').first().getByRole('link', { name: 'INV-1042' }).click();
    await expect(page.getByTestId('credit-row')).toHaveCount(1, { timeout: 3000 });
  }).toPass({ timeout: 120_000 });
  await expect(page.getByTestId('balance')).toContainText('825.50');
});
