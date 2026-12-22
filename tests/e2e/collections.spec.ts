import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';

test('admin runs the reminders now and sees the counts', async ({ page }) => {
  requireRole('admin');
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Collections' }).click();
  await page.getByTestId('run-now').click();
  await expect(page.getByTestId('run-result')).toContainText('Planned');
});

test('finance does not see run-now', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Collections' }).click();
  await expect(page.getByRole('heading', { name: 'Collections' })).toBeVisible();
  await expect(page.getByTestId('run-now')).toHaveCount(0);
});
