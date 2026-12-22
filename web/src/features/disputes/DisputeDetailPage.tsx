import { Link, useParams } from 'react-router-dom';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { zodResolver } from '@hookform/resolvers/zod';
import { useDispute } from '../../api/queries';
import { useAddNote, useResolveDispute, useStartReview } from '../../api/mutations';
import type { Dispute } from '../../api/types';
import { useSession } from '../../auth/AuthProvider';
import { formatDateTime } from '../../lib/dates';
import { formatMoney, minorDigits, parseMinor } from '../../lib/money';
import { SelectField, TextArea, TextField } from '../../ui/Field';
import { Card, DisputeStateBadge, EmptyState, PageHeader, ProblemNote, Spinner } from '../../ui/parts';

export function DisputeDetailPage() {
  const { id = '' } = useParams();
  const q = useDispute(id);
  const { permissions } = useSession();
  if (q.isPending) return <Spinner label="Loading dispute" />;
  if (q.isError) return <ProblemNote error={q.error} onRetry={() => void q.refetch()} />;
  const { dispute: d, etag } = q.data;

  return (
    <>
      <PageHeader title={`Dispute ${d.id}`}><DisputeStateBadge state={d.state} /></PageHeader>
      <div className="grid gap-5 lg:grid-cols-3">
        <div className="lg:col-span-2 space-y-5">
          <Card testId="dispute-summary">
            <dl className="grid grid-cols-2 sm:grid-cols-3 gap-4 text-sm">
              <div><dt className="text-ink-soft">Invoice</dt><dd className="[overflow-wrap:anywhere]"><Link to={`/invoices/${d.invoice_id}`} data-testid="invoice-link">{d.invoice_id}</Link></dd></div>
              <div><dt className="text-ink-soft">Disputed amount</dt><dd data-testid="dispute-amount-value">{formatMoney(d.amount)}</dd></div>
              <div><dt className="text-ink-soft">Opened by</dt><dd>{d.opened_by}</dd></div>
              <div><dt className="text-ink-soft">Opened</dt><dd>{formatDateTime(d.created_at)}</dd></div>
              {d.outcome && <div><dt className="text-ink-soft">Outcome</dt><dd data-testid="outcome">{d.outcome}{d.credit ? ` · credit ${formatMoney(d.credit)}` : ''}</dd></div>}
              {d.resolved_by && <div><dt className="text-ink-soft">Resolved by</dt><dd>{d.resolved_by}</dd></div>}
            </dl>
            <p className="mt-4 pt-4 border-t border-line" data-testid="dispute-reason-text">{d.reason}</p>
          </Card>
          <Card title="Notes" testId="notes">
            {d.notes.length === 0 ? <EmptyState title="No notes yet" /> : (
              <ul className="space-y-3">
                {d.notes.map((n) => (
                  <li key={n.id} data-testid="note" className="border-l-2 border-line pl-3">
                    <p>{n.text}</p>
                    <p className="text-xs text-ink-soft">{n.author} · {formatDateTime(n.created_at)}</p>
                  </li>
                ))}
              </ul>
            )}
            {permissions.canManageDisputes && d.state !== 'resolved' && <NoteForm id={d.id} etag={etag} />}
          </Card>
        </div>
        {permissions.canManageDisputes && d.state !== 'resolved' && (
          <div className="space-y-5">
            {d.state === 'open' && <ReviewCard id={d.id} etag={etag} />}
            {d.state === 'under_review' && <ResolveCard dispute={d} etag={etag} />}
          </div>
        )}
      </div>
    </>
  );
}

function NoteForm({ id, etag }: { id: string; etag?: string }) {
  const schema = z.object({ text: z.string().trim().min(1, 'Write a note first.').max(4000, 'Keep notes under 4000 characters.') });
  type V = z.infer<typeof schema>;
  const { register, handleSubmit, reset, formState: { errors } } = useForm<V>({ resolver: zodResolver(schema), defaultValues: { text: '' } });
  const add = useAddNote();
  return (
    <form className="mt-4 space-y-3" data-testid="note-form" noValidate
      onSubmit={handleSubmit((v) => add.mutate({ id, etag, body: { text: v.text.trim() } }, { onSuccess: () => reset() }))}>
      <TextArea label="Add a note" error={errors.text?.message} {...register('text')} data-testid="note-text" />
      <button type="submit" className="btn-secondary" disabled={add.isPending} data-testid="note-submit">{add.isPending ? 'Adding…' : 'Add note'}</button>
      {add.isError && <ProblemNote error={add.error} />}
    </form>
  );
}

function ReviewCard({ id, etag }: { id: string; etag?: string }) {
  const review = useStartReview();
  return (
    <Card title="Review">
      <p className="text-sm text-ink-soft mb-3">Move this dispute to review before resolving it.</p>
      <button type="button" className="btn-primary" disabled={review.isPending} data-testid="start-review" onClick={() => review.mutate({ id, etag })}>
        {review.isPending ? 'Starting…' : 'Start review'}
      </button>
      {review.isError && <div className="mt-3"><ProblemNote error={review.error} /></div>}
    </Card>
  );
}

function ResolveCard({ dispute, etag }: { dispute: Dispute; etag?: string }) {
  const currency = dispute.amount.currency;
  const max = dispute.amount.amount;
  const schema = z
    .object({ outcome: z.enum(['upheld', 'rejected', 'settled']), credit: z.string() })
    .superRefine((v, ctx) => {
      if (v.outcome !== 'settled') return;
      const m = parseMinor(v.credit, currency);
      if (m === null || m <= 0) ctx.addIssue({ code: 'custom', path: ['credit'], message: `A settled dispute needs a credit in ${currency}, for example ${minorDigits(currency) ? '25.00' : '25'}.` });
      else if (m > max) ctx.addIssue({ code: 'custom', path: ['credit'], message: `The credit cannot be more than the disputed ${formatMoney(dispute.amount)}.` });
    });
  type V = z.infer<typeof schema>;
  const { register, handleSubmit, watch, formState: { errors } } = useForm<V>({ resolver: zodResolver(schema), defaultValues: { outcome: 'upheld', credit: '' } });
  const resolve = useResolveDispute();
  const outcome = watch('outcome');
  return (
    <Card title="Resolve" testId="resolve-card">
      <form className="space-y-3" noValidate data-testid="resolve-form"
        onSubmit={handleSubmit((v) => resolve.mutate({
          id: dispute.id, etag,
          body: v.outcome === 'settled' ? { outcome: v.outcome, credit: { amount: parseMinor(v.credit, currency) ?? 0, currency } } : { outcome: v.outcome },
        }))}>
        <SelectField label="Outcome" {...register('outcome')} data-testid="resolve-outcome">
          <option value="upheld">Upheld</option>
          <option value="rejected">Rejected</option>
          <option value="settled">Settled</option>
        </SelectField>
        {outcome === 'settled' && <TextField label={`Credit (${currency})`} inputMode="decimal" error={errors.credit?.message} {...register('credit')} data-testid="resolve-credit" />}
        <button type="submit" className="btn-primary" disabled={resolve.isPending} data-testid="resolve-submit">{resolve.isPending ? 'Resolving…' : 'Resolve dispute'}</button>
        {resolve.isError && <ProblemNote error={resolve.error} />}
      </form>
    </Card>
  );
}
