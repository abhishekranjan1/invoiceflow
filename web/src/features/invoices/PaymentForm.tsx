import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { zodResolver } from '@hookform/resolvers/zod';
import { useRecordPayment } from '../../api/mutations';
import type { Invoice } from '../../api/types';
import { minorDigits, parseMinor } from '../../lib/money';
import { TextField } from '../../ui/Field';
import { ProblemNote } from '../../ui/parts';

export function PaymentForm({ invoice }: { invoice: Invoice }) {
  const currency = invoice.currency;
  const schema = z.object({
    amount: z.string().refine((v) => {
      const m = parseMinor(v, currency);
      return m !== null && m > 0;
    }, `Enter an amount in ${currency}, for example ${minorDigits(currency) ? '125.50' : '125'}.`),
  });
  type Values = z.infer<typeof schema>;
  const { register, handleSubmit, reset, formState: { errors } } = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { amount: '' } });
  const record = useRecordPayment(invoice.id);

  return (
    <form
      className="mt-4 pt-4 border-t border-line flex flex-wrap items-end gap-3"
      data-testid="payment-form"
      onSubmit={handleSubmit((v) => {
        const amount = parseMinor(v.amount, currency) ?? 0;
        record.mutate({ amount: { amount, currency } }, { onSuccess: () => reset() });
      })}
      noValidate
    >
      <div className="grow max-w-xs">
        <TextField label={`Record a payment (${currency})`} inputMode="decimal" error={errors.amount?.message} {...register('amount')} data-testid="payment-amount" />
      </div>
      <button type="submit" className="btn-primary" disabled={record.isPending} data-testid="payment-submit">
        {record.isPending ? 'Recording…' : 'Record payment'}
      </button>
      {record.isError && <div className="basis-full"><ProblemNote error={record.error} /></div>}
    </form>
  );
}
