import type { ReactNode } from 'react';
import { describeError } from '../lib/problem';
import type { InvoiceStatus, DisputeState, ReminderState } from '../api/types';

export function Spinner({ label = 'Loading' }: { label?: string }) {
  return (
    <div role="status" data-testid="loading" className="flex items-center gap-2 text-ink-soft py-6">
      <span className="inline-block h-4 w-4 rounded-full border-2 border-teal border-t-transparent animate-spin" aria-hidden />
      <span>{label}…</span>
    </div>
  );
}

export function EmptyState({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div data-testid="empty" className="text-center py-10 px-4 text-ink-soft border border-dashed border-line rounded-lg">
      <p className="font-heading text-lg text-ink">{title}</p>
      {children && <p className="mt-1 text-sm">{children}</p>}
    </div>
  );
}

/** The inline-error convention: the problem detail, the request id, and an optional retry. */
export function ProblemNote({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const d = describeError(error);
  return (
    <div role="alert" data-testid="problem" className="rounded-lg border border-rose-ink/30 bg-rose-tint text-rose-ink px-4 py-3 text-sm">
      <p>{d.detail}</p>
      {d.fields.length > 0 && (
        <ul className="list-disc ml-5 mt-1">
          {d.fields.map((f) => (
            <li key={f.field + f.message}>{f.field ? `${f.field}: ` : ''}{f.message}</li>
          ))}
        </ul>
      )}
      {d.requestId && <p className="mt-1 text-xs">Request id: <code data-testid="problem-request-id">{d.requestId}</code></p>}
      {onRetry && (
        <button type="button" className="btn-secondary mt-2" onClick={onRetry}>
          Try again
        </button>
      )}
    </div>
  );
}

/** A gateway section reported as unavailable renders this instead of failing the page. */
export function Unavailable({ what, onRetry, testId }: { what: string; onRetry: () => void; testId?: string }) {
  return (
    <p data-testid={testId ?? 'section-unavailable'} className="text-sm text-amber-ink bg-amber-tint rounded-md px-3 py-2">
      {what} is unavailable right now.{' '}
      <button type="button" className="underline font-medium" onClick={onRetry}>
        Retry
      </button>
    </p>
  );
}

const tones = {
  neutral: 'bg-[#ece8dc] text-ink',
  good: 'bg-teal-tint text-teal-dark',
  warn: 'bg-amber-tint text-amber-ink',
  bad: 'bg-rose-tint text-rose-ink',
} as const;

export function Badge({ tone = 'neutral', children, testId }: { tone?: keyof typeof tones; children: ReactNode; testId?: string }) {
  return (
    <span data-testid={testId} className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-medium whitespace-nowrap ${tones[tone]}`}>
      {children}
    </span>
  );
}

const label = (s: string) => s.replace(/_/g, ' ');

export function InvoiceStatusBadge({ status, overdue }: { status: InvoiceStatus; overdue?: boolean }) {
  if (overdue && status !== 'paid' && status !== 'void') return <Badge tone="bad" testId="status-badge">overdue</Badge>;
  const tone = status === 'paid' ? 'good' : status === 'partially_paid' ? 'warn' : 'neutral';
  return <Badge tone={tone} testId="status-badge">{label(status)}</Badge>;
}

export function DisputeStateBadge({ state }: { state: DisputeState | 'none' }) {
  const tone = state === 'open' ? 'bad' : state === 'under_review' ? 'warn' : state === 'resolved' ? 'good' : 'neutral';
  return <Badge tone={tone} testId="dispute-state">{label(state)}</Badge>;
}

export function ReminderStateBadge({ state }: { state: ReminderState }) {
  const tone = state === 'sent' ? 'good' : state === 'suppressed' ? 'warn' : state === 'failed' ? 'bad' : 'neutral';
  return <Badge tone={tone} testId="reminder-state">{label(state)}</Badge>;
}

export function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-3 mb-5">
      <h1 className="font-heading text-2xl sm:text-3xl text-ink min-w-0 [overflow-wrap:anywhere]">{title}</h1>
      {children}
    </div>
  );
}

export function Card({ title, children, testId, actions }: { title?: string; children: ReactNode; testId?: string; actions?: ReactNode }) {
  return (
    <section data-testid={testId} className="bg-card border border-line rounded-xl p-4 sm:p-5">
      {(title || actions) && (
        <div className="flex items-center justify-between mb-3">
          {title && <h2 className="font-heading text-lg">{title}</h2>}
          {actions}
        </div>
      )}
      {children}
    </section>
  );
}
