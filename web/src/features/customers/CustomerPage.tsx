import { Link, useParams } from 'react-router-dom';
import { useCustomer, useCustomerInvoices } from '../../api/queries';
import { formatDate } from '../../lib/dates';
import { formatMoney, sumByCurrency } from '../../lib/money';
import { Card, EmptyState, InvoiceStatusBadge, PageHeader, ProblemNote, Spinner } from '../../ui/parts';

export function CustomerPage() {
  const { id = '' } = useParams();
  const customer = useCustomer(id);
  const invoices = useCustomerInvoices(id);

  if (customer.isPending) return <Spinner label="Loading customer" />;
  if (customer.isError) return <ProblemNote error={customer.error} onRetry={() => void customer.refetch()} />;
  const items = invoices.data?.items ?? [];
  const overdue = items.filter((i) => i.overdue);
  const overdueTotals = sumByCurrency(overdue.map((i) => i.balance));
  const owedTotals = sumByCurrency(items.filter((i) => i.status === 'open' || i.status === 'partially_paid').map((i) => i.balance));

  return (
    <>
      <PageHeader title={customer.data.name} />
      <p className="text-sm text-ink-soft -mt-3 mb-5">{customer.data.email ?? 'No email on file'}</p>
      <div className="grid gap-4 sm:grid-cols-3 mb-5">
        <Card testId="overdue-total">
          <p className="text-sm text-ink-soft">Overdue</p>
          {invoices.isSuccess ? (
            overdueTotals.length === 0 ? <p className="font-heading text-2xl" data-testid="overdue-amount">Nothing overdue</p> :
              overdueTotals.map((m) => <p key={m.currency} className="font-heading text-2xl text-rose-ink" data-testid="overdue-amount">{formatMoney(m)}</p>)
          ) : <p className="text-sm">…</p>}
          <p className="text-sm text-ink-soft mt-1" data-testid="overdue-count">{overdue.length} overdue invoice{overdue.length === 1 ? '' : 's'}</p>
        </Card>
        <Card testId="owed-total">
          <p className="text-sm text-ink-soft">Total owed</p>
          {owedTotals.length === 0 ? <p className="font-heading text-2xl">Nothing owed</p> :
            owedTotals.map((m) => <p key={m.currency} className="font-heading text-2xl">{formatMoney(m)}</p>)}
        </Card>
        <Card>
          <p className="text-sm text-ink-soft">Invoices</p>
          <p className="font-heading text-2xl">{items.length}</p>
        </Card>
      </div>
      <Card title="Invoices" testId="customer-invoices">
        {invoices.isPending && <Spinner label="Loading invoices" />}
        {invoices.isError && <ProblemNote error={invoices.error} onRetry={() => void invoices.refetch()} />}
        {invoices.isSuccess && items.length === 0 && <EmptyState title="No invoices for this customer" />}
        {items.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full">
              <thead><tr className="border-b border-line">
                <th scope="col" className="th">Number</th><th scope="col" className="th">Status</th><th scope="col" className="th">Due</th><th scope="col" className="th text-right">Balance</th>
              </tr></thead>
              <tbody>
                {items.map((i) => (
                  <tr key={i.id} className="border-b border-line last:border-0" data-testid="customer-invoice-row">
                    <td className="td"><Link to={`/invoices/${i.id}`}>{i.number}</Link></td>
                    <td className="td"><InvoiceStatusBadge status={i.status} overdue={i.overdue} /></td>
                    <td className="td whitespace-nowrap">{formatDate(i.due_date)}</td>
                    <td className="td text-right whitespace-nowrap">{formatMoney(i.balance)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  );
}
