import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { resetDemo, seedManyInvoices } from './support';

// List behaviour: every filter, search, paging and the empty state, against real data.
test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ request }) => {
  await resetDemo(request);
});
test.afterAll(async ({ request }) => {
  await resetDemo(request);
});

const rows = (page: import('@playwright/test').Page) => page.getByTestId('invoice-row');

test('status filter narrows the list', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByTestId('filter-status').selectOption('paid');
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText('INV-1039');
  await page.getByTestId('filter-status').selectOption('open');
  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).filter({ hasText: 'INV-1041' })).toHaveCount(1);
  await expect(rows(page).filter({ hasText: 'INV-1042' })).toHaveCount(1);
  await page.getByTestId('filter-status').selectOption('void');
  await expect(page.getByTestId('empty')).toContainText('No invoices match');
});

test('customer filter and overdue filter combine', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByTestId('filter-customer').selectOption({ label: 'Atlas Supply' });
  await expect(rows(page)).toHaveCount(3);
  await page.getByTestId('filter-overdue').check();
  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).filter({ hasText: 'INV-1039' })).toHaveCount(0);
  await page.getByTestId('filter-overdue').uncheck();
  await expect(rows(page)).toHaveCount(3);
});

test('searching by invoice number finds one invoice, and a miss shows the empty state', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByTestId('search-number').fill('INV-1041');
  await page.getByTestId('search-submit').click();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText('INV-1041');
  await page.getByTestId('search-number').fill('INV-9999');
  await page.getByTestId('search-submit').click();
  await expect(page.getByTestId('empty')).toBeVisible();
});

test('the list pages 25 at a time and Load more brings the rest', async ({ page, request }) => {
  requireRole('viewer');
  await seedManyInvoices(request, 30); // 30 new + 3 demo invoices = 33
  await signIn(page, 'viewer');
  await expect(rows(page)).toHaveCount(25);
  await page.getByTestId('load-more').click();
  await expect(rows(page)).toHaveCount(33);
  await expect(page.getByTestId('load-more')).toHaveCount(0);
  await expect(rows(page).filter({ hasText: 'PG-030' })).toHaveCount(1);
  // No row appears twice across pages.
  const numbers = await rows(page).locator('td:first-child').allInnerTexts();
  expect(new Set(numbers).size).toBe(numbers.length);
});

test('the customer list searches by name', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Customers' }).click();
  await page.getByTestId('customer-search').fill('Paging');
  await page.getByRole('button', { name: 'Search' }).click();
  await expect(page.getByRole('link', { name: 'Paging Supplies' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Atlas Supply' })).toHaveCount(0);
  await page.getByRole('link', { name: 'Paging Supplies' }).click();
  await expect(page.getByTestId('overdue-amount')).toContainText('Nothing overdue');
  await expect(page.getByTestId('customer-invoice-row')).toHaveCount(30);
});
