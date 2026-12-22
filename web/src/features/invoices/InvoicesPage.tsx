import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useCustomers, useInvoices } from '../../api/queries';
import type { InvoiceStatus } from '../../api/types';
import { formatDate } from '../../lib/dates';
import { formatMoney } from '../../lib/money';
import { EmptyState, InvoiceStatusBadge, PageHeader, ProblemNote, Spinner } from '../../ui/parts';
import { SelectField, TextField } from '../../ui/Field';

const statuses: InvoiceStatus[] = ['draft', 'open', 'partially_paid', 'paid', 'void'];

export function InvoicesPage() {
  const [params, setParams] = useSearchParams();
  const status = (params.get('status') ?? '') as InvoiceStatus | '';
  const overdue = params.get('overdue') === 'true';
  const customerId = params.get('customer') ?? '';
  const number = params.get('number') ?? '';
  const [draft, setDraft] = useState(number);

  const customers = useCustomers();
  const names = new Map((customers.data?.items ?? []).map((c) => [c.id, c.name]));
  const q = useInvoices({ status, overdue, customer_id: customerId || undefined, number: number || undefined });
  const rows = q.data?.pages.flatMap((p) => p.items) ?? [];

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v) next.set(k, v);
    else next.delete(k);
    setParams(next, { replace: true });
  };

  return (
    <>
      <PageHeader title="Invoices" />
      <form
        role="search"
        aria-label="Filter invoices"
        className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5 items-end mb-5"
        onSubmit={(e) => {
          e.preventDefault();
          set('number', draft.trim());
        }}
      >
        <SelectField label="Status" value={status} onChange={(e) => set('status', e.target.value)} data-testid="filter-status">
          <option value="">All statuses</option>
          {statuses.map((s) => <option key={s} value={s}>{s.replace('_', ' ')}</option>)}
        </SelectField>
        <SelectField label="Customer" value={customerId} onChange={(e) => set('customer', e.target.value)} data-testid="filter-customer">
          <option value="">All customers</option>
          {[...names].map(([id, n]) => <option key={id} value={id}>{n}</option>)}
        </SelectField>
        <TextField label="Invoice number" value={draft} onChange={(e) => setDraft(e.target.value)} placeholder="INV-1042" data-testid="search-number" />
        <label className="flex items-center gap-2 text-sm pb-2">
          <input type="checkbox" checked={overdue} onChange={(e) => set('overdue', e.target.checked ? 'true' : '')} data-testid="filter-overdue" className="h-4 w-4 accent-teal" />
          Overdue only
        </label>
        <button type="submit" className="btn-secondary" data-testid="search-submit">Search</button>
      </form>

      {q.isPending && <Spinner label="Loading invoices" />}
      {q.isError && <ProblemNote error={q.error} onRetry={() => void q.refetch()} />}
      {q.isSuccess && rows.length === 0 && <EmptyState title="No invoices match">Try clearing a filter.</EmptyState>}
      {rows.length > 0 && (
        <div className="overflow-x-auto bg-card border border-line rounded-xl">
          <table className="w-full" data-testid="invoice-table">
            <caption className="sr-only">Invoices</caption>
            <thead className="border-b border-line">
              <tr>
                <th scope="col" className="th">Number</th>
                <th scope="col" className="th">Customer</th>
                <th scope="col" className="th">Status</th>
                <th scope="col" className="th">Due</th>
                <th scope="col" className="th text-right">Total</th>
                <th scope="col" className="th text-right">Balance</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((inv) => (
                <tr key={inv.id} className="border-b border-line last:border-0" data-testid="invoice-row">
                  <td className="td"><Link to={`/invoices/${inv.id}`}>{inv.number}</Link></td>
                  <td className="td"><Link to={`/customers/${inv.customer_id}`}>{names.get(inv.customer_id) ?? inv.customer_id}</Link></td>
                  <td className="td"><InvoiceStatusBadge status={inv.status} overdue={inv.overdue} /></td>
                  <td className="td whitespace-nowrap">{formatDate(inv.due_date)}</td>
                  <td className="td text-right whitespace-nowrap">{formatMoney(inv.total)}</td>
                  <td className="td text-right whitespace-nowrap">{formatMoney(inv.balance)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {q.hasNextPage && (
        <div className="mt-4 text-center">
          <button type="button" className="btn-secondary" data-testid="load-more" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
            {q.isFetchingNextPage ? 'Loading…' : 'Load more'}
          </button>
        </div>
      )}
    </>
  );
}
