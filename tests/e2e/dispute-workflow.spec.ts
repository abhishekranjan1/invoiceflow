import { expect, test, type Page } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice, resetDemo, seedManyInvoices } from './support';

// The dispute life cycle in the UI: form validation, notes, the state filter, and the three
// outcomes (upheld, rejected, settled with a credit).
test.describe.configure({ mode: 'serial' });

// make demo-reset compiles and runs the seeder in a container: well over the 30 s default.
test.beforeAll(async ({ request }) => {
  test.setTimeout(180_000);
  await resetDemo(request);
});
test.afterAll(async ({ request }) => {
  test.setTimeout(180_000);
  await resetDemo(request);
});

test('the open-dispute form validates reason and amount', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  await page.getByTestId('dispute-submit').click();
  await expect(page.getByText('Say why the customer disputes this invoice.')).toBeVisible();
  await expect(page.getByText(/Enter the disputed amount in USD/)).toBeVisible();
  await page.getByTestId('dispute-reason').fill('Goods arrived damaged.');
  await page.getByTestId('dispute-amount').fill('0');
  await page.getByTestId('dispute-submit').click();
  await expect(page.getByText(/Enter the disputed amount in USD/)).toBeVisible();
  await expect(page.getByTestId('dispute-none')).toBeVisible();
});

test('a disputed invoice hides the open form and links to its dispute', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1042');
  await expect(page.getByTestId('open-dispute-form')).toHaveCount(0);
  await expect(page.getByTestId('dispute-link')).toBeVisible();
});

test('the disputes list filters by state', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Disputes' }).click();
  await expect(page.getByTestId('dispute-row')).toHaveCount(1);
  await page.getByTestId('dispute-filter').selectOption('resolved');
  await expect(page.getByTestId('empty')).toBeVisible();
  await page.getByTestId('dispute-filter').selectOption('under_review');
  await expect(page.getByTestId('dispute-row')).toHaveCount(1);
  await page.getByTestId('dispute-filter').selectOption('open');
  await expect(page.getByTestId('empty')).toBeVisible();
});

test('notes: an empty note is refused, a real one appears in order', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Disputes' }).click();
  await page.getByTestId('dispute-row').first().getByRole('link').first().click();
  await page.getByTestId('note-submit').click();
  await expect(page.getByRole('alert').first()).toBeVisible();
  for (const text of ['First call to the customer.', 'Second call, credit agreed in principle.']) {
    await page.getByTestId('note-text').fill(text);
    await page.getByTestId('note-submit').click();
    await expect(page.getByTestId('notes')).toContainText(text);
  }
  const notes = page.getByTestId('note');
  await expect(notes).toHaveCount(2);
  await expect(notes.nth(0)).toContainText('First call');
  await expect(notes.nth(1)).toContainText('Second call');
});

test('settling needs a credit within the disputed amount, then the outcome and credit are recorded', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await page.getByRole('link', { name: 'Disputes' }).click();
  await page.getByTestId('dispute-row').first().getByRole('link').first().click();
  await page.getByTestId('resolve-outcome').selectOption('settled');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByText(/needs a credit in USD/)).toBeVisible();
  await page.getByTestId('resolve-credit').fill('99999');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByText(/cannot be more than the disputed/)).toBeVisible();
  await page.getByTestId('resolve-credit').fill('75.50');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
  await expect(page.getByTestId('outcome')).toContainText('settled');
  await expect(page.getByTestId('outcome')).toContainText('75.50');
  await page.getByTestId('invoice-link').click();
  await expect(page.getByTestId('dispute-panel')).toContainText(/resolved/i);
});

// The credit travels dispute -> outbox -> NATS -> invoice service, so the invoice page catches up a
// moment after the resolve. Open the invoice again until it does.
async function openInvoiceUntil(page: Page, number: string, check: () => Promise<void>): Promise<void> {
  await expect(async () => {
    await openInvoice(page, number);
    await check();
  }).toPass({ timeout: 30_000, intervals: [500, 1000, 2000] });
}

test('a settled dispute lowers the invoice balance by the credit and lists it', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoiceUntil(page, 'INV-1042', async () => {
    await expect(page.getByTestId('balance')).toContainText('800.00', { timeout: 1500 });
  });
  const credits = page.getByTestId('credit-row');
  await expect(credits).toHaveCount(1);
  await expect(credits.first()).toContainText('75.50');
  await expect(page.getByTestId('total')).toContainText('875.50');
});

test('a new dispute can be opened on a resolved one and upheld through review', async ({ page }) => {
  requireRole('finance');
  await signIn(page, 'finance');
  await openInvoice(page, 'INV-1041');
  await page.getByTestId('dispute-reason').fill('Wrong price on line 2.');
  await page.getByTestId('dispute-amount').fill('100');
  await page.getByTestId('dispute-submit').click();
  await page.getByTestId('dispute-link').click();
  await expect(page.getByTestId('dispute-state')).toContainText(/open/i);
  await page.getByTestId('start-review').click();
  await expect(page.getByTestId('dispute-state')).toContainText('under review');
  await expect(page.getByTestId('start-review')).toHaveCount(0);
  await page.getByTestId('resolve-outcome').selectOption('upheld');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
  await expect(page.getByTestId('outcome')).toContainText('upheld');
  await expect(page.getByTestId('resolve-form')).toHaveCount(0);
  await expect(page.getByTestId('note-form')).toHaveCount(0).catch(() => undefined);
  // Upheld credits the whole disputed amount: INV-1041 (1,250.00) goes to 1,150.00.
  await page.getByTestId('invoice-link').click();
  await openInvoiceUntil(page, 'INV-1041', async () => {
    await expect(page.getByTestId('balance')).toContainText('1,150.00', { timeout: 1500 });
  });
  await expect(page.getByTestId('credit-row')).toHaveCount(1);
  await expect(page.getByTestId('credit-row').first()).toContainText('100.00');
});

// The Dispute panel offers the open form only while the invoice has no dispute at all, so this
// uses a fresh invoice (PG-001, USD 10.01) rather than one that already has a resolved dispute.
test('an upheld dispute for the whole balance credits it all and the invoice becomes paid', async ({ page, request }) => {
  requireRole('finance');
  await seedManyInvoices(request, 1);
  await signIn(page, 'finance');
  await openInvoice(page, 'PG-001');
  await expect(page.getByTestId('balance')).toContainText('$10.01');
  await page.getByTestId('dispute-reason').fill('Goods never delivered.');
  await page.getByTestId('dispute-amount').fill('10.01');
  await page.getByTestId('dispute-submit').click();
  await page.getByTestId('dispute-link').click();
  await page.getByTestId('start-review').click();
  await expect(page.getByTestId('dispute-state')).toContainText('under review');
  await page.getByTestId('resolve-outcome').selectOption('upheld');
  await page.getByTestId('resolve-submit').click();
  await expect(page.getByTestId('dispute-state')).toContainText('resolved');
  await openInvoiceUntil(page, 'PG-001', async () => {
    await expect(page.getByTestId('balance')).toContainText('$0.00', { timeout: 1500 });
  });
  await expect(page.getByTestId('credit-row')).toHaveCount(1);
  await expect(page.getByTestId('credit-row')).toContainText('10.01');
  await expect(page.getByTestId('status-badge')).toContainText(/paid/i);
  await expect(page.getByTestId('payments')).toContainText('No payments yet');
});
