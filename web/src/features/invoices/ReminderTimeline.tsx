import type { ReminderList, Section } from '../../api/types';
import { formatDateTime } from '../../lib/dates';
import { Card, EmptyState, ReminderStateBadge, Unavailable } from '../../ui/parts';

const stepName = (n: number) => (n === 1 ? 'Friendly' : n === 2 ? 'Firm' : n === 3 ? 'Final' : `Step ${n}`);
const reason = (s: string) => s.replace(/_/g, ' ');

export function ReminderTimeline({ section, onRetry }: { section: Section<ReminderList>; onRetry: () => void }) {
  return (
    <Card title="Reminders" testId="reminder-timeline">
      {section.state === 'unavailable' ? (
        <Unavailable what="Reminders" onRetry={onRetry} testId="reminders-unavailable" />
      ) : section.data.items.length === 0 ? (
        <EmptyState title="No reminders planned" />
      ) : (
        <ol className="space-y-3">
          {[...section.data.items].sort((a, b) => a.step - b.step).map((r) => (
            <li key={r.id} data-testid="reminder-step" className="border-l-2 border-teal pl-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium">{r.step}. {stepName(r.step)}</span>
                <ReminderStateBadge state={r.state} />
              </div>
              <p className="text-sm text-ink-soft">Due {formatDateTime(r.due_at)}</p>
              {r.suppression_reason && (
                <p className="text-sm text-amber-ink mt-1" data-testid="suppression">
                  Paused: <span data-testid="suppression-reason">{reason(r.suppression_reason)}</span>
                  {r.resume_at && <> · resumes <span data-testid="resume-at">{formatDateTime(r.resume_at)}</span></>}
                </p>
              )}
            </li>
          ))}
        </ol>
      )}
    </Card>
  );
}
