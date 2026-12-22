import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useCustomers } from '../../api/queries';
import { formatDate } from '../../lib/dates';
import { EmptyState, PageHeader, ProblemNote, Spinner } from '../../ui/parts';
import { TextField } from '../../ui/Field';

export function CustomersPage() {
  const [draft, setDraft] = useState('');
  const [query, setQuery] = useState('');
  const q = useCustomers(query);
  return (
    <>
      <PageHeader title="Customers" />
      <form role="search" className="flex items-end gap-3 mb-5 max-w-md" onSubmit={(e) => { e.preventDefault(); setQuery(draft.trim()); }}>
        <div className="grow"><TextField label="Search by name" value={draft} onChange={(e) => setDraft(e.target.value)} data-testid="customer-search" /></div>
        <button type="submit" className="btn-secondary">Search</button>
      </form>
      {q.isPending && <Spinner label="Loading customers" />}
      {q.isError && <ProblemNote error={q.error} onRetry={() => void q.refetch()} />}
      {q.isSuccess && q.data.items.length === 0 && <EmptyState title="No customers found" />}
      {q.isSuccess && q.data.items.length > 0 && (
        <ul className="bg-card border border-line rounded-xl divide-y divide-line" data-testid="customer-list">
          {q.data.items.map((c) => (
            <li key={c.id} className="px-4 py-3 flex flex-wrap justify-between gap-2">
              <Link to={`/customers/${c.id}`}>{c.name}</Link>
              <span className="text-sm text-ink-soft">{c.email ?? 'no email'} · since {formatDate(c.created_at)}</span>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
