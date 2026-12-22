import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice, resetDemo } from './support';

// Every screen at phone, tablet and desktop widths: nothing overflows sideways, and an automated
// accessibility scan finds no serious or critical problems. Screens are saved for review.
const shots = process.env.E2E_SHOTS_DIR ?? new URL('./journey-shots', import.meta.url).pathname;
const sizes = [
  { name: 'phone', width: 360, height: 740 },
  { name: 'tablet', width: 768, height: 1024 },
  { name: 'desktop', width: 1280, height: 800 },
];
const screens: { name: string; go: (p: Page) => Promise<void> }[] = [
  { name: 'invoices', go: async (p) => { await p.getByRole('link', { name: 'Invoices' }).click(); await expect(p.getByTestId('invoice-row').first()).toBeVisible(); } },
  { name: 'invoice-detail', go: async (p) => { await openInvoice(p, 'INV-1042'); await expect(p.getByTestId('reminder-timeline')).toBeVisible(); } },
  { name: 'customers', go: async (p) => { await p.getByRole('link', { name: 'Customers' }).click(); await expect(p.getByRole('link', { name: 'Atlas Supply' })).toBeVisible(); } },
  { name: 'customer', go: async (p) => { await p.getByRole('link', { name: 'Customers' }).click(); await p.getByRole('link', { name: 'Atlas Supply' }).click(); await expect(p.getByTestId('overdue-total')).toBeVisible(); } },
  { name: 'disputes', go: async (p) => { await p.getByRole('link', { name: 'Disputes' }).click(); await expect(p.getByTestId('dispute-row').first()).toBeVisible(); } },
  { name: 'dispute-detail', go: async (p) => { await p.getByRole('link', { name: 'Disputes' }).click(); await p.getByTestId('dispute-row').first().getByRole('link').first().click(); await expect(p.getByTestId('dispute-summary')).toBeVisible(); } },
  { name: 'collections', go: async (p) => { await p.getByRole('link', { name: 'Collections' }).click(); await expect(p.getByRole('heading', { name: 'Collections' })).toBeVisible(); } },
];

test.beforeAll(async ({ request }) => {
  await resetDemo(request);
});

for (const size of sizes) {
  test(`all screens at ${size.name} (${size.width}px): no sideways overflow, no serious accessibility problems`, async ({ page }) => {
    requireRole('admin');
    await page.setViewportSize({ width: size.width, height: size.height });
    await signIn(page, 'admin');
    for (const s of screens) {
      await s.go(page);
      await page.waitForLoadState('networkidle');
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow, `${s.name} overflows sideways by ${overflow}px at ${size.width}px`).toBeLessThanOrEqual(1);
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze();
      const bad = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
      expect(bad.map((v) => `${v.id}: ${v.help} (${v.nodes.length} nodes)`), `${s.name} at ${size.width}px`).toEqual([]);
      await page.screenshot({ path: `${shots}/responsive-${size.name}-${s.name}.png`, fullPage: true });
    }
  });
}

test('the sign-in page is usable by keyboard alone', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByTestId('sign-in-button')).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(page.getByTestId('sign-in-button')).toBeFocused();
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze();
  expect(result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')).toEqual([]);
});
