import { Link, useParams } from 'react-router-dom';
import { useInvoiceView } from '../../api/queries';
import type { Invoice, InvoiceView } from '../../api/types';
import { formatDate, formatDateTime } from '../../lib/dates';
import { formatMoney } from '../../lib/money';
import { Card, EmptyState, InvoiceStatusBadge, PageHeader, ProblemNote, Spinner, Unavailable } from '../../ui/parts';
import { useSession } from '../../auth/AuthProvider';
import { DisputePanel } from './DisputePanel';
import { ReminderTimeline } from './ReminderTimeline';
import { PaymentForm } from './PaymentForm';

export function InvoiceDetailPage() {
  const { id = '' } = useParams();
  const q = useInvoiceView(id);
  const { permissions } = useSession();

  if (q.isPending) return <Spinner label="Loading invoice" />;
  if (q.isError) return <ProblemNote error={q.error} onRetry={() => void q.refetch()} />;
  const view: InvoiceView = q.data;
  const inv = view.invoice;
  const retry = () => void q.refetch();

  return (
    <>
      <PageHeader title={`Invoice ${inv.number}`}>
        <InvoiceStatusBadge status={inv.status} overdue={inv.overdue} />
      </PageHeader>
      <div className="grid gap-5 lg:grid-cols-3">
        <div className="lg:col-span-2 space-y-5">
          <Card testId="invoice-header">
            <dl className="grid grid-cols-2 sm:grid-cols-4 gap-4 text-sm">
              <div>
                <dt className="text-ink-soft">Customer</dt>
                <dd data-testid="customer-name">
                  {view.customer.state === 'ok' ? (
                    <Link to={`/customers/${inv.customer_id}`}>{view.customer.data.name}</Link>
                  ) : (
                    <Unavailable what="Customer" onRetry={retry} testId="customer-unavailable" />
                  )}
                </dd>
              </div>
              <div><dt className="text-ink-soft">Issued</dt><dd>{formatDate(inv.issue_date)}</dd></div>
              <div><dt className="text-ink-soft">Due</dt><dd data-testid="due-date">{formatDate(inv.due_date)}</dd></div>
              <div><dt className="text-ink-soft">Currency</dt><dd>{inv.currency}</dd></div>
            </dl>
            <dl className="grid grid-cols-2 gap-4 mt-4 pt-4 border-t border-line">
              <div><dt className="text-ink-soft text-sm">Total</dt><dd className="font-heading text-xl" data-testid="total">{formatMoney(inv.total)}</dd></div>
              <div><dt className="text-ink-soft text-sm">Balance due</dt><dd className="font-heading text-xl" data-testid="balance">{formatMoney(inv.balance)}</dd></div>
            </dl>
          </Card>
          <Lines inv={inv} />
          <Payments inv={inv} canRecord={permissions.canRecordPayments} />
          <Credits inv={inv} />
        </div>
        <div className="space-y-5">
          <DisputePanel invoiceId={inv.id} invoice={inv} section={view.dispute} onRetry={retry} />
          <ReminderTimeline section={view.reminders} onRetry={retry} />
        </div>
      </div>
    </>
  );
}

function Lines({ inv }: { inv: Invoice }) {
  return (
    <Card title="Line items" testId="line-items">
      <div className="overflow-x-auto">
        <table className="w-full">
          <thead>
            <tr className="border-b border-line">
              <th scope="col" className="th">Description</th>
              <th scope="col" className="th text-right">Qty</th>
              <th scope="col" className="th text-right">Unit price</th>
              <th scope="col" className="th text-right">Amount</th>
            </tr>
          </thead>
          <tbody>
            {inv.lines.map((l, i) => (
              <tr key={i} className="border-b border-line last:border-0">
                <td className="td">{l.description}</td>
                <td className="td text-right">{l.quantity}</td>
                <td className="td text-right whitespace-nowrap">{formatMoney(l.unit_price)}</td>
                <td className="td text-right whitespace-nowrap">
                  {formatMoney(l.amount ?? { amount: l.unit_price.amount * l.quantity, currency: l.unit_price.currency })}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function Payments({ inv, canRecord }: { inv: Invoice; canRecord: boolean }) {
  const open = inv.status === 'open' || inv.status === 'partially_paid';
  return (
    <Card title="Payments" testId="payments">
      {inv.payments.length === 0 ? (
        <EmptyState title="No payments yet" />
      ) : (
        <ul className="divide-y divide-line">
          {inv.payments.map((p) => (
            <li key={p.id} className="py-2 flex justify-between text-sm" data-testid="payment-row">
              <span>{formatDateTime(p.paid_at)}</span>
              <span>{formatMoney(p.amount)}</span>
            </li>
          ))}
        </ul>
      )}
      {canRecord && open && <PaymentForm invoice={inv} />}
    </Card>
  );
}

function Credits({ inv }: { inv: Invoice }) {
  return (
    <Card title="Credits" testId="credits">
      {inv.credits.length === 0 ? (
        <EmptyState title="No credits" />
      ) : (
        <ul className="divide-y divide-line">
          {inv.credits.map((c) => (
            <li key={c.id} className="py-2 flex justify-between text-sm" data-testid="credit-row">
              <span>
                {formatDateTime(c.created_at)} <span className="text-ink-soft">from dispute</span>{' '}
                <Link to={`/disputes/${c.dispute_id}`}>{c.dispute_id}</Link>
              </span>
              <span>{formatMoney(c.amount)}</span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
