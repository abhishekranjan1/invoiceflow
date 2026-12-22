import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';

test('an anonymous visitor lands on the sign-in page', async ({ page }) => {
  await page.goto('/invoices');
  await expect(page.getByTestId('sign-in')).toBeVisible();
});

test('sign in with Dex, see the invoices list, sign out', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await expect(page.getByRole('heading', { name: 'Invoices' })).toBeVisible();
  await expect(page.getByTestId('invoice-row').first()).toBeVisible();
  // Tokens are memory only: nothing token-like is persisted in localStorage.
  const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }));
  expect(stored).not.toMatch(/access_token|eyJ/);
  await page.getByTestId('sign-out').click();
  await expect(page.getByTestId('sign-in')).toBeVisible();
});
