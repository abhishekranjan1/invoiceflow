import { expect, test } from '@playwright/test';
import { openCustomerInvoice, requireRole, signIn } from './helpers';

test('invoice detail for the demo account shows totals and the reminder timeline', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await openCustomerInvoice(page, 'Atlas Supply');
  await expect(page.getByTestId('total')).toBeVisible();
  await expect(page.getByTestId('line-items')).toBeVisible();
  await expect(page.getByTestId('dispute-panel')).toBeVisible();
  await expect(page.getByTestId('reminder-timeline')).toBeVisible();
});

test('a viewer sees no write actions', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await openCustomerInvoice(page, 'Atlas Supply');
  await expect(page.getByTestId('open-dispute-form')).toHaveCount(0);
  await expect(page.getByTestId('payment-form')).toHaveCount(0);
});

test('the customer page shows overdue totals', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Customers' }).click();
  await page.getByRole('link', { name: 'Atlas Supply' }).click();
  await expect(page.getByTestId('overdue-total')).toBeVisible();
});
