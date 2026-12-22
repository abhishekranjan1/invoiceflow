import { expect, test } from '@playwright/test';
import { openInvoice } from './support';
import { requireRole, signIn, type Role } from './helpers';

// What each role sees and can do, in the UI. The services enforce it again (see the gateway
// role matrix); this proves the screens do not offer what would be refused.
const matrix: { role: Role; payments: boolean; disputes: boolean; runNow: boolean }[] = [
  { role: 'viewer', payments: false, disputes: false, runNow: false },
  { role: 'collections_agent', payments: false, disputes: false, runNow: false },
  { role: 'finance', payments: true, disputes: true, runNow: false },
  { role: 'admin', payments: true, disputes: true, runNow: true },
];

for (const c of matrix) {
  test(`${c.role}: the screens offer exactly its actions`, async ({ page }) => {
    requireRole(c.role);
    await signIn(page, c.role);
    await expect(page.getByTestId('roles')).toContainText(c.role);
    // Every role can read every list.
    for (const name of ['Invoices', 'Customers', 'Disputes', 'Collections']) {
      await page.getByRole('link', { name }).click();
      await expect(page.getByRole('heading', { name })).toBeVisible();
      await expect(page.getByTestId('problem')).toHaveCount(0);
    }
    await expect(page.getByTestId('run-now')).toHaveCount(c.runNow ? 1 : 0);
    // INV-1041 has no dispute, so the open-dispute form is the thing that varies by role.
    await openInvoice(page, 'INV-1041');
    await expect(page.getByTestId('payment-form')).toHaveCount(c.payments ? 1 : 0);
    await expect(page.getByTestId('open-dispute-form')).toHaveCount(c.disputes ? 1 : 0);
  });
}
