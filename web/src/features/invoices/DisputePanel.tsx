import { Link } from 'react-router-dom';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { zodResolver } from '@hookform/resolvers/zod';
import { useOpenDispute } from '../../api/mutations';
import type { DisputeStatus, Invoice, Section } from '../../api/types';
import { useSession } from '../../auth/AuthProvider';
import { minorDigits, parseMinor } from '../../lib/money';
import { TextArea, TextField } from '../../ui/Field';
import { Card, DisputeStateBadge, ProblemNote, Unavailable } from '../../ui/parts';

export function DisputePanel({ invoiceId, invoice, section, onRetry }: { invoiceId: string; invoice: Invoice; section: Section<DisputeStatus>; onRetry: () => void }) {
  const { permissions } = useSession();
  return (
    <Card title="Dispute" testId="dispute-panel">
      {section.state === 'unavailable' ? (
        <Unavailable what="Dispute status" onRetry={onRetry} testId="dispute-unavailable" />
      ) : section.data.state === 'none' ? (
        <>
          <p className="text-sm text-ink-soft" data-testid="dispute-none">No dispute on this invoice.</p>
          {permissions.canManageDisputes && invoice.status !== 'void' && <OpenForm invoiceId={invoiceId} invoice={invoice} />}
        </>
      ) : (
        <div className="space-y-2">
          <DisputeStateBadge state={section.data.state} />
          {section.data.dispute_id && (
            <p><Link to={`/disputes/${section.data.dispute_id}`} data-testid="dispute-link">View dispute</Link></p>
          )}
        </div>
      )}
    </Card>
  );
}

function OpenForm({ invoiceId, invoice }: { invoiceId: string; invoice: Invoice }) {
  const currency = invoice.currency;
  const schema = z.object({
    reason: z.string().trim().min(1, 'Say why the customer disputes this invoice.').max(2000, 'Keep the reason under 2000 characters.'),
    amount: z.string().refine((v) => {
      const m = parseMinor(v, currency);
      return m !== null && m > 0;
    }, `Enter the disputed amount in ${currency}, for example ${minorDigits(currency) ? '125.50' : '125'}.`),
  });
  type Values = z.infer<typeof schema>;
  const { register, handleSubmit, reset, formState: { errors } } = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { reason: '', amount: '' } });
  const open = useOpenDispute(invoiceId);

  return (
    <form
      className="mt-3 space-y-3"
      data-testid="open-dispute-form"
      noValidate
      onSubmit={handleSubmit((v) => {
        open.mutate({ reason: v.reason.trim(), amount: { amount: parseMinor(v.amount, currency) ?? 0, currency } }, { onSuccess: () => reset() });
      })}
    >
      <TextArea label="Reason" error={errors.reason?.message} {...register('reason')} data-testid="dispute-reason" />
      <TextField label={`Disputed amount (${currency})`} inputMode="decimal" error={errors.amount?.message} {...register('amount')} data-testid="dispute-amount" />
      <button type="submit" className="btn-primary" disabled={open.isPending} data-testid="dispute-submit">
        {open.isPending ? 'Opening…' : 'Open a dispute'}
      </button>
      {open.isError && <ProblemNote error={open.error} />}
    </form>
  );
}
