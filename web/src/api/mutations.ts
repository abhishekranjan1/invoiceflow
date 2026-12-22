import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { Span } from '@opentelemetry/api';
import { api } from './client';
import { endAction, startAction } from '../telemetry/telemetry';
import { newIdempotencyKey } from '../lib/id';
import { useToast } from '../ui/toast';
import { describeError } from '../lib/problem';
import type { Dispute, Invoice, OpenDisputeRequest, RecordPaymentRequest, ResolveRequest, RunResult } from './types';

interface CallCtx {
  idempotencyKey: string;
  span: Span;
}

interface ActionOptions<V, R> {
  /** Telemetry action name and the label used in toasts. */
  name: string;
  successMessage: string;
  run: (vars: V, ctx: CallCtx) => Promise<R>;
  /** Query roots to refetch afterwards. */
  invalidate?: string[];
  onDone?: (result: R, vars: V) => void;
}

/**
 * One convention for every mutation: a span per user action, a fresh Idempotency-Key per attempt,
 * a toast on success and on failure (the failure toast shows the problem detail and request id),
 * and the error stays on the mutation so the form can also show it inline.
 */
function useAction<V, R>(o: ActionOptions<V, R>) {
  const qc = useQueryClient();
  const toast = useToast();
  return useMutation<R, unknown, V>({
    mutationFn: async (vars) => {
      const span = startAction(o.name);
      try {
        const r = await o.run(vars, { idempotencyKey: newIdempotencyKey(), span });
        endAction(span);
        return r;
      } catch (e) {
        endAction(span, e);
        throw e;
      }
    },
    onSuccess: async (result, vars) => {
      toast.success(o.successMessage);
      await Promise.all((o.invalidate ?? []).map((k) => qc.invalidateQueries({ queryKey: [k] })));
      o.onDone?.(result, vars);
    },
    onError: (err) => {
      const d = describeError(err);
      toast.error(d.detail, d.requestId);
    },
  });
}

export function useOpenDispute(invoiceId: string) {
  return useAction<OpenDisputeRequest, Dispute>({
    name: 'dispute.open',
    successMessage: 'Dispute opened.',
    run: (body, c) => api.post<Dispute>(`/api/v1/invoices/${invoiceId}/disputes`, { body, idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['invoice-view', 'disputes'],
  });
}

interface DisputeChange<B> {
  id: string;
  etag?: string;
  body: B;
}

export function useAddNote() {
  return useAction<DisputeChange<{ text: string }>, Dispute>({
    name: 'dispute.note',
    successMessage: 'Note added.',
    run: (v, c) => api.post<Dispute>(`/api/v1/disputes/${v.id}/notes`, { body: v.body, ifMatch: v.etag, idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['dispute'],
  });
}

export function useStartReview() {
  return useAction<{ id: string; etag?: string }, Dispute>({
    name: 'dispute.review',
    successMessage: 'Review started.',
    run: (v, c) => api.post<Dispute>(`/api/v1/disputes/${v.id}/review`, { ifMatch: v.etag, idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['dispute', 'disputes', 'invoice-view'],
  });
}

export function useResolveDispute() {
  return useAction<DisputeChange<ResolveRequest>, Dispute>({
    name: 'dispute.resolve',
    successMessage: 'Dispute resolved.',
    run: (v, c) => api.post<Dispute>(`/api/v1/disputes/${v.id}/resolve`, { body: v.body, ifMatch: v.etag, idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['dispute', 'disputes', 'invoice-view', 'invoices'],
  });
}

export function useRecordPayment(invoiceId: string) {
  return useAction<RecordPaymentRequest, Invoice>({
    name: 'payment.record',
    successMessage: 'Payment recorded.',
    run: (body, c) => api.post<Invoice>(`/api/v1/invoices/${invoiceId}/payments`, { body, idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['invoice-view', 'invoices', 'customer-invoices'],
  });
}

export function useRunReminders() {
  return useAction<void, RunResult>({
    name: 'reminders.run_now',
    successMessage: 'Reminder run finished.',
    run: (_v, c) => api.post<RunResult>('/api/v1/admin/reminder-runs', { idempotencyKey: c.idempotencyKey, span: c.span }).then((r) => r.data),
    invalidate: ['reminders', 'invoice-view'],
  });
}
