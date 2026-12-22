import { expect, test } from '@playwright/test';
import { openCustomerInvoice, requireRole, signIn } from './helpers';

test('finance opens a dispute, starts review and resolves it', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openCustomerInvoice(page, 'Atlas Supply');
  await page.getByTestId('dispute-reason').fill('Delivered quantity did not match the order.');
  await page.getByTestId('dispute-amount').fill('10');
  await page.getByTestId('dispute-submit').click();
  await expect(page.getByTestId('dispute-link')).toBeVisible();
  await page.getByTestId('dispute-link').click();
  await page.getByTestId('start-review').click();
  await expect(page.getByTestId('dispute-state')).toContainText('under review');
  await page.getByTestId('resolve-outcome').selectOption('rejected');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
});

test('a viewer reads disputes but cannot act', async ({ page }) => {
  requireRole('viewer');
  await signIn(page, 'viewer');
  await page.getByRole('link', { name: 'Disputes' }).click();
  await expect(page.getByRole('heading', { name: 'Disputes' })).toBeVisible();
  const first = page.getByTestId('dispute-row').first();
  if (await first.count()) {
    await first.getByRole('link').first().click();
    await expect(page.getByTestId('start-review')).toHaveCount(0);
  }
});
