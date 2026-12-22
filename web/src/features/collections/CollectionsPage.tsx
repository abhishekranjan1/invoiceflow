import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useReminders } from '../../api/queries';
import { useRunReminders } from '../../api/mutations';
import type { ReminderRow, ReminderState } from '../../api/types';
import { useSession } from '../../auth/AuthProvider';
import { formatDateTime } from '../../lib/dates';
import { Card, EmptyState, PageHeader, ProblemNote, ReminderStateBadge, Spinner } from '../../ui/parts';
import { SelectField } from '../../ui/Field';

export function CollectionsPage() {
  const { permissions } = useSession();
  const [state, setState] = useState<ReminderState | ''>('');
  const q = useReminders(state);
  const run = useRunReminders();
  const rows = q.data?.pages.flatMap((p) => p.items) ?? [];
  const upcoming = rows.filter((r) => r.state === 'scheduled' || r.state === 'sending' || (r.state === 'suppressed' && r.resume_at));
  const recent = rows.filter((r) => !upcoming.includes(r));

  return (
    <>
      <PageHeader title="Collections">
        {permissions.canRunReminders && (
          <button type="button" className="btn-primary" data-testid="run-now" disabled={run.isPending} onClick={() => run.mutate()}>
            {run.isPending ? 'Running…' : 'Run reminders now'}
          </button>
        )}
      </PageHeader>
      {run.isError && <div className="mb-4"><ProblemNote error={run.error} /></div>}
      {run.isSuccess && (
        <p className="mb-4 text-sm bg-teal-tint text-teal-dark rounded-md px-3 py-2" data-testid="run-result">
          Planned {run.data.planned}, sent {run.data.allowed}, suppressed {run.data.suppressed}, deferred {run.data.deferred}.
        </p>
      )}
      <div className="max-w-xs mb-5">
        <SelectField label="Reminder state" value={state} data-testid="reminder-filter" onChange={(e) => setState(e.target.value as ReminderState | '')}>
          <option value="">All</option>
          {(['scheduled', 'sending', 'sent', 'suppressed', 'failed'] as const).map((s) => <option key={s} value={s}>{s}</option>)}
        </SelectField>
      </div>
      {q.isPending && <Spinner label="Loading reminders" />}
      {q.isError && <ProblemNote error={q.error} onRetry={() => void q.refetch()} />}
      {q.isSuccess && rows.length === 0 && <EmptyState title="No reminders yet">Reminders appear once an invoice is overdue.</EmptyState>}
      {rows.length > 0 && (
        <div className="grid gap-5 lg:grid-cols-2">
          <Group title="Upcoming" testId="upcoming" rows={upcoming} />
          <Group title="Recent" testId="recent" rows={recent} />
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

function Group({ title, rows, testId }: { title: string; rows: ReminderRow[]; testId: string }) {
  return (
    <Card title={title} testId={testId}>
      {rows.length === 0 ? <EmptyState title={`Nothing ${title.toLowerCase()}`} /> : (
        <ul className="divide-y divide-line">
          {rows.map((r) => (
            <li key={r.id} className="py-2.5" data-testid="reminder-row">
              <div className="flex justify-between gap-2 items-center">
                <Link to={`/invoices/${r.invoice_id}`}>{r.invoice_id}</Link>
                <ReminderStateBadge state={r.state} />
              </div>
              <p className="text-sm text-ink-soft">Step {r.step} · due {formatDateTime(r.due_at)}</p>
              {r.suppression_reason && <p className="text-sm text-amber-ink">Paused: {r.suppression_reason.replace(/_/g, ' ')}{r.resume_at ? ` · resumes ${formatDateTime(r.resume_at)}` : ''}</p>}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
