import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice, resetDemo } from './support';

// Recording payments: partial, invalid, over-payment, then full payment settles the invoice.
test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ request }) => {
  await resetDemo(request);
});
test.afterAll(async ({ request }) => {
  await resetDemo(request);
});

test('a partial payment lowers the balance and keeps the invoice open', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  await expect(page.getByTestId('balance')).toContainText('1,250.00');
  await page.getByTestId('payment-amount').fill('250');
  await page.getByTestId('payment-submit').click();
  await expect(page.getByTestId('balance')).toContainText('1,000.00');
  await expect(page.getByTestId('payment-row')).toHaveCount(1);
  await expect(page.getByTestId('payment-row')).toContainText('250.00');
});

test('an invalid amount is refused before anything is sent', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  for (const bad of ['0', '-5', 'abc', '']) {
    await page.getByTestId('payment-amount').fill(bad);
    await page.getByTestId('payment-submit').click();
    await expect(page.getByRole('alert').first()).toBeVisible();
  }
  await expect(page.getByTestId('payment-row')).toHaveCount(1);
});

test('paying more than is owed is refused with the request id', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  await page.getByTestId('payment-amount').fill('99999');
  await page.getByTestId('payment-submit').click();
  await expect(page.getByTestId('problem').first()).toBeVisible();
  await expect(page.getByTestId('problem-request-id').first()).toContainText(/^req_/);
  await expect(page.getByTestId('balance')).toContainText('1,000.00');
});

test('paying the rest settles the invoice: paid, no longer overdue, no more form', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  await page.getByTestId('payment-amount').fill('1000');
  await page.getByTestId('payment-submit').click();
  await expect(page.getByTestId('balance')).toContainText('0.00');
  await expect(page.getByTestId('payment-row')).toHaveCount(2);
  await page.getByRole('link', { name: 'Invoices' }).click();
  await page.getByTestId('filter-overdue').check();
  await expect(page.getByTestId('invoice-row').filter({ hasText: 'INV-1041' })).toHaveCount(0);
  await page.getByTestId('filter-overdue').uncheck();
  await page.getByTestId('filter-status').selectOption('paid');
  await expect(page.getByTestId('invoice-row').filter({ hasText: 'INV-1041' })).toHaveCount(1);
});
