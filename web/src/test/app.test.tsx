import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { server } from '../mocks/server';
import { ids } from '../mocks/data';
import { fakeAuth, renderApp } from './render';

describe('sign in', () => {
  it('shows the sign-in page when signed out and starts sign-in on click', async () => {
    const auth = fakeAuth(null);
    renderApp('/invoices', null, auth);
    expect(await screen.findByTestId('sign-in')).toBeInTheDocument();
    await userEvent.click(screen.getByTestId('sign-in-button'));
    expect(auth.signIn).toHaveBeenCalledWith('/invoices');
  });

  it('re-authenticates by redirect when a 401 comes back', async () => {
    const auth = fakeAuth('finance');
    server.use(http.get('*/api/v1/invoices', () => HttpResponse.json({ title: 'Unauthorized', status: 401, detail: 'expired' }, { status: 401 })));
    renderApp('/invoices', 'finance', auth);
    await waitFor(() => expect(auth.signIn).toHaveBeenCalledTimes(1));
  });

  it('shows who is signed in with their roles', async () => {
    renderApp('/invoices', 'admin');
    expect(await screen.findByTestId('roles')).toHaveTextContent('admin');
  });
});

describe('invoices list', () => {
  it('lists invoices with status badges and loads more with the cursor', async () => {
    renderApp('/invoices');
    await waitFor(() => expect(screen.getAllByTestId('invoice-row')).toHaveLength(25));
    expect(screen.getAllByTestId('status-badge')[0]).toHaveTextContent('overdue');
    await userEvent.click(screen.getByTestId('load-more'));
    await waitFor(() => expect(screen.getAllByTestId('invoice-row')).toHaveLength(35));
    expect(screen.queryByTestId('load-more')).not.toBeInTheDocument();
  });

  it('filters by status and shows the empty state', async () => {
    renderApp('/invoices?status=void');
    expect(await screen.findByTestId('empty')).toHaveTextContent('No invoices match');
  });

  it('filters overdue only', async () => {
    renderApp('/invoices?overdue=true');
    await waitFor(() => expect(screen.getAllByTestId('invoice-row')).toHaveLength(3));
  });

  it('shows the problem detail and request id when the list fails', async () => {
    server.use(http.get('*/api/v1/invoices', () => HttpResponse.json({ title: 'Down', status: 503, detail: 'Invoice service is down.', request_id: 'req_77' }, { status: 503 })));
    renderApp('/invoices');
    expect(await screen.findByTestId('problem')).toHaveTextContent('Invoice service is down.');
    expect(screen.getByTestId('problem-request-id')).toHaveTextContent('req_77');
  });
});

describe('invoice detail', () => {
  it('shows totals, lines, payments, dispute panel and the reminder timeline with the suppression reason', async () => {
    renderApp(`/invoices/${ids.invOverdue}`);
    expect(await screen.findByTestId('total')).toHaveTextContent('$5,700.00');
    expect(screen.getByTestId('line-items')).toHaveTextContent('Warehouse racking');
    expect(screen.getByTestId('dispute-none')).toBeInTheDocument();
    const steps = await screen.findAllByTestId('reminder-step');
    expect(steps).toHaveLength(3);
    expect(screen.getByTestId('suppression-reason')).toHaveTextContent('outside business hours');
    expect(screen.getByTestId('resume-at')).not.toBeEmptyDOMElement();
  });

  it('shows an empty Credits card when the invoice has no credits', async () => {
    renderApp(`/invoices/${ids.invOverdue}`);
    const card = await screen.findByTestId('credits');
    expect(card).toHaveTextContent('No credits');
    expect(within(card).queryAllByTestId('credit-row')).toHaveLength(0);
  });

  it('lists each credit and the balance that already reflects it', async () => {
    server.use(http.get('*/api/v1/invoice-view/:id', ({ params }) => HttpResponse.json({
      invoice: {
        id: params.id, customer_id: ids.atlas, number: 'INV-1043', status: 'partially_paid', issue_date: '2026-11-01', due_date: '2026-11-20',
        currency: 'USD', overdue: true, created_at: '2026-11-01T08:00:00Z', payments: [],
        lines: [{ description: 'Pallet jacks', quantity: 6, unit_price: { amount: 45000, currency: 'USD' }, amount: { amount: 270000, currency: 'USD' } }],
        credits: [{ id: 'crd_1', dispute_id: ids.dispute, amount: { amount: 7550, currency: 'USD' }, created_at: '2026-12-01T10:00:00Z' }],
        total: { amount: 270000, currency: 'USD' }, balance: { amount: 262450, currency: 'USD' },
      },
      customer: { state: 'unavailable' },
      dispute: { state: 'ok', data: { invoice_id: params.id, state: 'resolved', dispute_id: ids.dispute } },
      reminders: { state: 'unavailable' },
    })));
    renderApp(`/invoices/${ids.invDisputed}`);
    const rows = await screen.findAllByTestId('credit-row');
    expect(rows).toHaveLength(1);
    expect(rows[0]).toHaveTextContent('$75.50');
    expect(within(rows[0]!).getByRole('link')).toHaveAttribute('href', `/disputes/${ids.dispute}`);
    expect(screen.getByTestId('balance')).toHaveTextContent('$2,624.50');
  });

  it('resolving a dispute as settled credits the invoice', async () => {
    renderApp(`/disputes/${ids.dispute}`);
    await userEvent.click(await screen.findByTestId('start-review'));
    await screen.findByText('Review started.');
    await userEvent.selectOptions(await screen.findByTestId('resolve-outcome'), 'settled');
    await userEvent.type(screen.getByTestId('resolve-credit'), '400');
    await userEvent.click(screen.getByTestId('resolve-submit'));
    await screen.findByText('Dispute resolved.');
    cleanup();
    renderApp(`/invoices/${ids.invDisputed}`);
    expect(await screen.findAllByTestId('credit-row')).toHaveLength(1);
    expect(screen.getByTestId('balance')).toHaveTextContent('$2,300.00');
  });

  it('links to the dispute when one exists', async () => {
    renderApp(`/invoices/${ids.invDisputed}`);
    const link = await screen.findByTestId('dispute-link');
    expect(link).toHaveAttribute('href', `/disputes/${ids.dispute}`);
    expect(screen.getByTestId('dispute-state')).toHaveTextContent('open');
  });

  it('renders an unavailable section inline without failing the page', async () => {
    renderApp(`/invoices/${ids.invFlaky}`);
    expect(await screen.findByTestId('reminders-unavailable')).toHaveTextContent(/unavailable/i);
    expect(screen.getByTestId('total')).toHaveTextContent('€3,000.00');
  });

  it('shows a 404 problem for a missing invoice', async () => {
    renderApp('/invoices/inv_missing');
    expect(await screen.findByTestId('problem')).toHaveTextContent('does not exist');
  });

  it('hides write actions from a viewer and shows them to finance', async () => {
    const { unmount } = renderApp(`/invoices/${ids.invOverdue}`, 'viewer');
    await screen.findByTestId('dispute-none');
    expect(screen.queryByTestId('open-dispute-form')).not.toBeInTheDocument();
    expect(screen.queryByTestId('payment-form')).not.toBeInTheDocument();
    unmount();
    renderApp(`/invoices/${ids.invOverdue}`, 'finance');
    expect(await screen.findByTestId('open-dispute-form')).toBeInTheDocument();
    expect(screen.getByTestId('payment-form')).toBeInTheDocument();
  });

  it('validates the dispute form, then opens a dispute with an Idempotency-Key', async () => {
    let key: string | null = null;
    let body: unknown;
    server.use(http.post('*/api/v1/invoices/:id/disputes', async ({ request }) => {
      key = request.headers.get('Idempotency-Key');
      body = await request.json();
      return HttpResponse.json({ id: 'dsp_new', invoice_id: ids.invOverdue, reason: 'x', amount: { amount: 5000, currency: 'USD' }, state: 'open', notes: [], opened_by: 'a', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' }, { status: 201 });
    }));
    renderApp(`/invoices/${ids.invOverdue}`);
    await userEvent.click(await screen.findByTestId('dispute-submit'));
    expect(await screen.findByText(/Say why the customer disputes/)).toBeInTheDocument();
    await userEvent.type(screen.getByTestId('dispute-reason'), 'Wrong quantity');
    await userEvent.type(screen.getByTestId('dispute-amount'), '50');
    await userEvent.click(screen.getByTestId('dispute-submit'));
    expect(await screen.findByText('Dispute opened.')).toBeInTheDocument();
    expect(key).toMatch(/^[0-9a-f-]{36}$/);
    expect(body).toEqual({ reason: 'Wrong quantity', amount: { amount: 5000, currency: 'USD' } });
  });

  it('shows a conflict toast with detail and request id when opening a second dispute', async () => {
    renderApp(`/invoices/${ids.invDisputed}`);
    // The disputed invoice shows the link, not the form; force a conflict through the unpaid one.
    await screen.findByTestId('dispute-link');
    server.use(http.post('*/api/v1/invoices/:id/disputes', () => HttpResponse.json({ title: 'Conflict', status: 409, detail: 'Already has an open dispute.', request_id: 'req_c1' }, { status: 409 })));
    const { unmount } = renderApp(`/invoices/${ids.invOverdue}`);
    await userEvent.type(await screen.findByTestId('dispute-reason'), 'x');
    await userEvent.type(screen.getByTestId('dispute-amount'), '1');
    await userEvent.click(screen.getByTestId('dispute-submit'));
    const toast = await screen.findByTestId('toast-error');
    expect(toast).toHaveTextContent('Already has an open dispute.');
    expect(within(toast).getByTestId('toast-request-id')).toHaveTextContent('req_c1');
    unmount();
  });

  it('records a payment in minor units', async () => {
    let body: unknown;
    server.use(http.post('*/api/v1/invoices/:id/payments', async ({ request }) => { body = await request.json(); return HttpResponse.json({}, { status: 201 }); }));
    renderApp(`/invoices/${ids.invOverdue}`);
    await userEvent.type(await screen.findByTestId('payment-amount'), '1,250.50');
    await userEvent.click(screen.getByTestId('payment-submit'));
    await screen.findByText('Payment recorded.');
    expect(body).toEqual({ amount: { amount: 125050, currency: 'USD' } });
  });
});

describe('customer page', () => {
  it('shows overdue totals for Atlas Supply', async () => {
    renderApp(`/customers/${ids.atlas}`);
    expect(await screen.findByRole('heading', { name: 'Atlas Supply' })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByTestId('overdue-amount')).toHaveTextContent('$8,400.00'));
    expect(screen.getByTestId('overdue-count')).toHaveTextContent('2 overdue invoices');
  });
});

describe('disputes', () => {
  it('lists disputes and opens one', async () => {
    renderApp('/disputes');
    expect(await screen.findAllByTestId('dispute-row')).toHaveLength(1);
  });

  it('finance starts review then resolves as settled, sending If-Match', async () => {
    const matches: Array<string | null> = [];
    server.events.on('request:start', ({ request }) => { if (request.method === 'POST') matches.push(request.headers.get('If-Match')); });
    renderApp(`/disputes/${ids.dispute}`);
    await userEvent.click(await screen.findByTestId('start-review'));
    await screen.findByText('Review started.');
    await userEvent.selectOptions(await screen.findByTestId('resolve-outcome'), 'settled');
    await userEvent.click(screen.getByTestId('resolve-submit'));
    expect(await screen.findByText(/A settled dispute needs a credit/)).toBeInTheDocument();
    await userEvent.type(screen.getByTestId('resolve-credit'), '999');
    await userEvent.click(screen.getByTestId('resolve-submit'));
    expect(await screen.findByText(/cannot be more than the disputed/)).toBeInTheDocument();
    await userEvent.clear(screen.getByTestId('resolve-credit'));
    await userEvent.type(screen.getByTestId('resolve-credit'), '400');
    await userEvent.click(screen.getByTestId('resolve-submit'));
    await screen.findByText('Dispute resolved.');
    await waitFor(() => expect(screen.getByTestId('outcome')).toHaveTextContent('settled · credit $400.00'));
    expect(matches).toEqual(['"v1"', '"v2"']);
    server.events.removeAllListeners();
  });

  it('a viewer sees the dispute but no actions', async () => {
    renderApp(`/disputes/${ids.dispute}`, 'viewer');
    await screen.findByTestId('dispute-summary');
    expect(screen.queryByTestId('start-review')).not.toBeInTheDocument();
    expect(screen.queryByTestId('note-form')).not.toBeInTheDocument();
  });

  it('adds a note', async () => {
    renderApp(`/disputes/${ids.dispute}`);
    await userEvent.type(await screen.findByTestId('note-text'), 'Called the customer');
    await userEvent.click(screen.getByTestId('note-submit'));
    await waitFor(() => expect(screen.getAllByTestId('note')).toHaveLength(2));
  });
});

describe('collections', () => {
  it('admin sees run-now and its result; finance does not', async () => {
    const { unmount } = renderApp('/collections', 'admin');
    await userEvent.click(await screen.findByTestId('run-now'));
    expect(await screen.findByTestId('run-result')).toHaveTextContent('Planned 2, sent 1, suppressed 1, deferred 0');
    unmount();
    renderApp('/collections', 'finance');
    await screen.findByTestId('upcoming');
    expect(screen.queryByTestId('run-now')).not.toBeInTheDocument();
  });

  it('splits upcoming from recent', async () => {
    renderApp('/collections', 'viewer');
    const upcoming = await screen.findByTestId('upcoming');
    expect(within(upcoming).getAllByTestId('reminder-row').length).toBeGreaterThan(0);
    expect(within(screen.getByTestId('recent')).getAllByTestId('reminder-row').length).toBeGreaterThan(0);
  });
});

describe('error boundary', () => {
  it('catches a render error', async () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    server.use(http.get('*/api/v1/me', () => HttpResponse.json({ user_id: 'u', tenant_id: 't' })));
    renderApp('/invoices');
    expect(await screen.findByTestId('error-boundary')).toBeInTheDocument();
    spy.mockRestore();
  });
});
