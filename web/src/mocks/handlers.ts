import { http, HttpResponse } from 'msw';
import type { Customer, Dispute, Invoice, Page, ReminderRow } from '../api/types';
import { ids, seedCustomers, seedDisputes, seedInvoices, seedReminders } from './data';

/** In-memory state behind the mock API; resetMock() restores the seed between tests. */
const state = {
  customers: [] as Customer[],
  invoices: [] as Invoice[],
  disputes: [] as Dispute[],
  reminders: [] as ReminderRow[],
  version: 1,
};

export function resetMock(): void {
  state.customers = seedCustomers();
  state.invoices = seedInvoices();
  state.disputes = seedDisputes();
  state.reminders = seedReminders();
  state.version = 1;
}
resetMock();

const problem = (status: number, title: string, detail: string, extra: object = {}) =>
  HttpResponse.json({ type: 'about:blank', title, status, detail, request_id: 'req_mock_0001', ...extra }, { status, headers: { 'Content-Type': 'application/problem+json' } });

function roleOf(req: Request): string | null {
  const m = /^Bearer mock\.(\w+)$/.exec(req.headers.get('Authorization') ?? '');
  return m ? (m[1] ?? null) : null;
}
const canWrite = (role: string | null) => role === 'finance' || role === 'admin';

function page<T>(all: T[], url: URL): Page<T> {
  const limit = Number(url.searchParams.get('limit') ?? 25);
  const start = Number(url.searchParams.get('cursor') ?? 0);
  const items = all.slice(start, start + limit);
  return start + limit < all.length ? { items, next_cursor: String(start + limit) } : { items };
}

const etag = () => `"v${state.version}"`;
const disputeResponse = (d: Dispute, status = 200) => HttpResponse.json(d, { status, headers: { ETag: etag() } });

// Mirrors the invoice service: settled credits the agreed credit, upheld the disputed amount, both
// cut to the balance; rejected credits nothing.
function creditInvoice(d: Dispute) {
  const inv = state.invoices.find((i) => i.id === d.invoice_id);
  const amount = d.outcome === 'settled' ? d.credit : d.outcome === 'upheld' ? d.amount : undefined;
  if (!inv || !amount || (inv.status !== 'open' && inv.status !== 'partially_paid')) return;
  const credited = Math.min(amount.amount, inv.balance.amount);
  if (credited <= 0) return;
  inv.credits.push({ id: `crd_${Date.now()}`, dispute_id: d.id, amount: { amount: credited, currency: inv.currency }, created_at: new Date().toISOString() });
  inv.balance = { ...inv.balance, amount: inv.balance.amount - credited };
  inv.status = inv.balance.amount === 0 ? 'paid' : 'partially_paid';
}

export const handlers = [
  http.get('*/api/v1/me', ({ request }) => {
    const role = roleOf(request);
    if (!role) return problem(401, 'Unauthorized', 'Sign in to continue.');
    return HttpResponse.json({ user_id: 'usr_mock', name: 'Dana Mock', email: 'dana@example.test', tenant_id: 'ten_mock', roles: [role] });
  }),

  http.get('*/api/v1/customers', ({ request }) => {
    const q = new URL(request.url).searchParams.get('query')?.toLowerCase();
    return HttpResponse.json({ items: state.customers.filter((c) => !q || c.name.toLowerCase().includes(q)) });
  }),
  http.get('*/api/v1/customers/:id', ({ params }) => {
    const c = state.customers.find((x) => x.id === params.id);
    return c ? HttpResponse.json(c) : problem(404, 'Not found', 'That customer does not exist.');
  }),

  http.get('*/api/v1/invoices', ({ request }) => {
    const url = new URL(request.url);
    const sp = url.searchParams;
    let rows = state.invoices;
    if (sp.get('status')) rows = rows.filter((i) => i.status === sp.get('status'));
    if (sp.get('overdue') === 'true') rows = rows.filter((i) => i.overdue);
    if (sp.get('customer_id')) rows = rows.filter((i) => i.customer_id === sp.get('customer_id'));
    if (sp.get('number')) rows = rows.filter((i) => i.number === sp.get('number'));
    return HttpResponse.json(page(rows, url));
  }),

  http.get('*/api/v1/invoice-view/:id', ({ params }) => {
    const inv = state.invoices.find((i) => i.id === params.id);
    if (!inv) return problem(404, 'Not found', 'That invoice does not exist.');
    const customer = state.customers.find((c) => c.id === inv.customer_id);
    const dispute = state.disputes.find((d) => d.invoice_id === inv.id);
    return HttpResponse.json({
      invoice: inv,
      customer: customer ? { state: 'ok', data: customer } : { state: 'unavailable' },
      dispute: { state: 'ok', data: { invoice_id: inv.id, state: dispute?.state ?? 'none', dispute_id: dispute?.id } },
      reminders: inv.id === ids.invFlaky
        ? { state: 'unavailable' }
        : { state: 'ok', data: { invoice_id: inv.id, items: state.reminders.filter((r) => r.invoice_id === inv.id) } },
    });
  }),

  http.post('*/api/v1/invoices/:id/payments', async ({ request, params }) => {
    if (!canWrite(roleOf(request))) return problem(403, 'Forbidden', 'Your role cannot record payments.');
    const body = (await request.json()) as { amount: { amount: number; currency: string } };
    const inv = state.invoices.find((i) => i.id === params.id);
    if (!inv) return problem(404, 'Not found', 'That invoice does not exist.');
    if (body.amount.amount > inv.balance.amount) {
      return problem(422, 'Validation failed', 'The payment is more than the balance.', { errors: [{ field: 'amount', code: 'too_large', message: 'Payment exceeds the balance.' }] });
    }
    inv.payments.push({ id: `pay_${Date.now()}`, amount: body.amount, paid_at: new Date().toISOString() });
    inv.balance = { ...inv.balance, amount: inv.balance.amount - body.amount.amount };
    inv.status = inv.balance.amount === 0 ? 'paid' : 'partially_paid';
    if (inv.status === 'paid') inv.overdue = false;
    return HttpResponse.json(inv, { status: 201 });
  }),

  http.post('*/api/v1/invoices/:id/disputes', async ({ request, params }) => {
    if (!canWrite(roleOf(request))) return problem(403, 'Forbidden', 'Your role cannot open disputes.');
    if (state.disputes.some((d) => d.invoice_id === params.id && d.state !== 'resolved')) {
      return problem(409, 'Conflict', 'This invoice already has an open dispute.', { code: 'dispute.already_open' });
    }
    const body = (await request.json()) as { reason: string; amount: Dispute['amount'] };
    const now = new Date().toISOString();
    const d: Dispute = { id: `dsp_${Date.now()}`, invoice_id: String(params.id), reason: body.reason, amount: body.amount, state: 'open', notes: [], opened_by: 'Dana Mock', created_at: now, updated_at: now };
    state.disputes.unshift(d);
    return disputeResponse(d, 201);
  }),

  http.get('*/api/v1/disputes', ({ request }) => {
    const url = new URL(request.url);
    const s = url.searchParams.get('state');
    return HttpResponse.json(page(state.disputes.filter((d) => !s || d.state === s), url));
  }),
  http.get('*/api/v1/disputes/:id', ({ params }) => {
    const d = state.disputes.find((x) => x.id === params.id);
    return d ? disputeResponse(d) : problem(404, 'Not found', 'That dispute does not exist.');
  }),
  http.post('*/api/v1/disputes/:id/notes', async ({ request, params }) => {
    if (!canWrite(roleOf(request))) return problem(403, 'Forbidden', 'Your role cannot add notes.');
    const d = state.disputes.find((x) => x.id === params.id);
    if (!d) return problem(404, 'Not found', 'That dispute does not exist.');
    const body = (await request.json()) as { text: string };
    d.notes.push({ id: `n${d.notes.length + 1}`, text: body.text, author: 'Dana Mock', created_at: new Date().toISOString() });
    state.version++;
    return disputeResponse(d, 201);
  }),
  http.post('*/api/v1/disputes/:id/review', ({ request, params }) => {
    if (!canWrite(roleOf(request))) return problem(403, 'Forbidden', 'Your role cannot start a review.');
    const d = state.disputes.find((x) => x.id === params.id);
    if (!d) return problem(404, 'Not found', 'That dispute does not exist.');
    if (d.state !== 'open') return problem(409, 'Conflict', 'Only an open dispute can go to review.');
    d.state = 'under_review';
    state.version++;
    return disputeResponse(d);
  }),
  http.post('*/api/v1/disputes/:id/resolve', async ({ request, params }) => {
    if (!canWrite(roleOf(request))) return problem(403, 'Forbidden', 'Your role cannot resolve disputes.');
    const d = state.disputes.find((x) => x.id === params.id);
    if (!d) return problem(404, 'Not found', 'That dispute does not exist.');
    if (d.state !== 'under_review') return problem(409, 'Conflict', 'Only a dispute under review can be resolved.');
    const body = (await request.json()) as Pick<Dispute, 'outcome' | 'credit'>;
    Object.assign(d, { state: 'resolved', outcome: body.outcome, credit: body.credit, resolved_by: 'Dana Mock', resolved_at: new Date().toISOString() });
    creditInvoice(d);
    state.version++;
    return disputeResponse(d);
  }),

  http.get('*/api/v1/reminders', ({ request }) => {
    const url = new URL(request.url);
    const s = url.searchParams.get('state');
    return HttpResponse.json(page(state.reminders.filter((r) => !s || r.state === s), url));
  }),
  http.post('*/api/v1/admin/reminder-runs', ({ request }) => {
    if (roleOf(request) !== 'admin') return problem(403, 'Forbidden', 'Only an admin can run reminders.');
    return HttpResponse.json({ planned: 2, allowed: 1, suppressed: 1, deferred: 0 });
  }),
];
