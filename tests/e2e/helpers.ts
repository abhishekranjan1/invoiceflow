import { expect, test, type Page } from '@playwright/test';

export type Role = 'viewer' | 'finance' | 'admin' | 'collections_agent';

/** Credentials come from the environment (Dex static users); a test skips when its role has none. */
export function credentials(role: Role): { email: string; password: string } | null {
  const key = role.toUpperCase();
  const email = process.env[`E2E_${key}_EMAIL`];
  const password = process.env[`E2E_${key}_PASSWORD`];
  return email && password ? { email, password } : null;
}

export function requireRole(role: Role): { email: string; password: string } {
  const c = credentials(role);
  test.skip(!c, `set E2E_${role.toUpperCase()}_EMAIL and E2E_${role.toUpperCase()}_PASSWORD`);
  return c!;
}

/** Signs in through the real Dex login form (authorization code flow with PKCE). */
export async function signIn(page: Page, role: Role): Promise<void> {
  const c = requireRole(role);
  await page.goto('/');
  await page.getByTestId('sign-in-button').click();
  await page.locator('input[name="login"]').fill(c.email);
  await page.locator('input[name="password"]').fill(c.password);
  await page.locator('button[type="submit"]').click();
  await expect(page.getByTestId('roles')).toContainText(role);
}

/** Opens the first invoice of the customer whose name matches, found through the Customers screen. */
export async function openCustomerInvoice(page: Page, customerName: string): Promise<void> {
  await page.getByRole('link', { name: 'Customers' }).click();
  await page.getByTestId('customer-search').fill(customerName);
  await page.getByRole('button', { name: 'Search' }).click();
  await page.getByRole('link', { name: customerName }).first().click();
  await page.getByTestId('customer-invoice-row').first().getByRole('link').click();
  await expect(page.getByTestId('invoice-header')).toBeVisible();
}
