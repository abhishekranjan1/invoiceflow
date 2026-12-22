import { execFileSync } from 'node:child_process';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, type APIRequestContext, type Page } from '@playwright/test';

// Shared helpers for the specs that change data. Every address and the tenant come from the
// environment; the defaults match the local Compose stack.
const here = dirname(fileURLToPath(import.meta.url));
export const root = resolve(here, '../..');
export const invoiceUrl = process.env.E2E_INVOICE_URL ?? 'http://127.0.0.1:8081';
export const mailpit = process.env.E2E_MAILPIT_URL ?? 'http://127.0.0.1:8025';
export const collections = process.env.E2E_COLLECTIONS_URL ?? 'http://127.0.0.1:8083';
export const tenant = process.env.E2E_TENANT ?? 'default';

const principal = { 'X-Principal-User': 'e2e', 'X-Principal-Tenant': tenant, 'X-Principal-Roles': 'admin' };

/** Puts the demo data back to "two overdue invoices, one disputed" and empties the mail catcher. */
export async function resetDemo(request: APIRequestContext): Promise<void> {
  execFileSync('make', ['demo-reset'], { cwd: root, stdio: 'pipe', env: { ...process.env, GO_NETWORK: process.env.GO_NETWORK ?? 'host' } });
  await request.delete(`${mailpit}/api/v1/messages`);
}

/** Moves the collections service clock to 12:00 UTC today, inside business hours. */
export async function setBusinessHoursClock(request: APIRequestContext): Promise<void> {
  const now = new Date().toISOString().slice(0, 10) + 'T12:00:00Z';
  const res = await request.put(`${collections}/v1/admin/clock`, { headers: principal, data: { now } });
  expect(res.ok()).toBeTruthy();
}

let keyCounter = 0;
async function post<T>(request: APIRequestContext, path: string, data: unknown): Promise<T> {
  const res = await request.post(`${invoiceUrl}${path}`, {
    headers: { ...principal, 'Idempotency-Key': `e2e-${Date.now()}-${++keyCounter}` },
    data,
  });
  expect(res.status(), `${path}: ${await res.text()}`).toBeLessThan(300);
  return (await res.json()) as T;
}

/** Creates a customer and `count` open invoices (PG-001...) through the invoice API, for paging tests. */
export async function seedManyInvoices(request: APIRequestContext, count: number): Promise<string> {
  const customer = await post<{ id: string }>(request, '/v1/customers', { name: 'Paging Supplies', email: 'ap@paging.example' });
  const today = new Date();
  const iso = (d: Date) => d.toISOString().slice(0, 10);
  const due = new Date(today.getTime() + 30 * 86400000);
  for (let i = 1; i <= count; i++) {
    await post(request, '/v1/invoices', {
      customer_id: customer.id,
      number: `PG-${String(i).padStart(3, '0')}`,
      issue_date: iso(today),
      due_date: iso(due),
      currency: 'USD',
      lines: [{ description: `Item ${i}`, quantity: 1, unit_price: { amount: 1000 + i, currency: 'USD' } }],
    });
  }
  return customer.id;
}

/** Opens an invoice from the invoices list by its number (clears the filters first). */
export async function openInvoice(page: Page, number: string): Promise<void> {
  await page.getByRole('link', { name: 'Invoices' }).click();
  await page.getByTestId('search-number').fill(number);
  await page.getByTestId('search-submit').click();
  await page.getByTestId('invoice-row').filter({ hasText: number }).getByRole('link', { name: number }).click();
  await expect(page.getByTestId('invoice-header')).toBeVisible();
}

/** Moves the router without a page load, which would drop the in-memory token. */
export async function goInApp(page: Page, path: string): Promise<void> {
  await page.evaluate((p) => {
    window.history.pushState({}, '', p);
    window.dispatchEvent(new PopStateEvent('popstate'));
  }, path);
}
