import { Link, useSearchParams } from 'react-router-dom';
import { useDisputes } from '../../api/queries';
import type { DisputeState } from '../../api/types';
import { formatDateTime } from '../../lib/dates';
import { formatMoney } from '../../lib/money';
import { DisputeStateBadge, EmptyState, PageHeader, ProblemNote, Spinner } from '../../ui/parts';
import { SelectField } from '../../ui/Field';

export function DisputesPage() {
  const [params, setParams] = useSearchParams();
  const state = (params.get('state') ?? '') as DisputeState | '';
  const q = useDisputes(state);
  const rows = q.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <>
      <PageHeader title="Disputes" />
      <div className="max-w-xs mb-5">
        <SelectField label="State" value={state} data-testid="dispute-filter"
          onChange={(e) => setParams(e.target.value ? { state: e.target.value } : {}, { replace: true })}>
          <option value="">All</option>
          <option value="open">Open</option>
          <option value="under_review">Under review</option>
          <option value="resolved">Resolved</option>
        </SelectField>
      </div>
      {q.isPending && <Spinner label="Loading disputes" />}
      {q.isError && <ProblemNote error={q.error} onRetry={() => void q.refetch()} />}
      {q.isSuccess && rows.length === 0 && <EmptyState title="No disputes" />}
      {rows.length > 0 && (
        <div className="overflow-x-auto bg-card border border-line rounded-xl">
          <table className="w-full" data-testid="dispute-table">
            <caption className="sr-only">Disputes</caption>
            <thead className="border-b border-line"><tr>
              <th scope="col" className="th">Dispute</th><th scope="col" className="th">Invoice</th><th scope="col" className="th">State</th>
              <th scope="col" className="th text-right">Amount</th><th scope="col" className="th">Opened</th>
            </tr></thead>
            <tbody>
              {rows.map((d) => (
                <tr key={d.id} className="border-b border-line last:border-0" data-testid="dispute-row">
                  <td className="td"><Link to={`/disputes/${d.id}`}>{d.id}</Link></td>
                  <td className="td"><Link to={`/invoices/${d.invoice_id}`}>{d.invoice_id}</Link></td>
                  <td className="td"><DisputeStateBadge state={d.state} /></td>
                  <td className="td text-right whitespace-nowrap">{formatMoney(d.amount)}</td>
                  <td className="td whitespace-nowrap">{formatDateTime(d.created_at)}</td>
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
