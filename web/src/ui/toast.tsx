import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react';

type Kind = 'success' | 'error';
interface ToastItem {
  id: number;
  kind: Kind;
  message: string;
  requestId?: string;
}

interface ToastApi {
  success: (message: string) => void;
  error: (message: string, requestId?: string) => void;
}

const ToastContext = createContext<ToastApi | null>(null);

export function useToast(): ToastApi {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error('useToast must be used inside <ToastProvider>');
  return ctx;
}

/** The single toast convention: success is brief, failure shows the problem detail and the request id. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const next = useRef(1);

  const dismiss = useCallback((id: number) => setItems((xs) => xs.filter((x) => x.id !== id)), []);
  const push = useCallback(
    (kind: Kind, message: string, requestId?: string) => {
      const id = next.current++;
      setItems((xs) => [...xs.slice(-3), { id, kind, message, requestId }]);
      if (kind === 'success') setTimeout(() => dismiss(id), 5000);
    },
    [dismiss],
  );
  const api = useMemo<ToastApi>(
    () => ({ success: (m) => push('success', m), error: (m, r) => push('error', m, r) }),
    [push],
  );

  return (
    <ToastContext.Provider value={api}>
      {children}
      <div className="fixed bottom-4 right-4 left-4 sm:left-auto z-50 flex flex-col gap-2 sm:w-96" aria-live="polite" data-testid="toasts">
        {items.map((t) => (
          <div
            key={t.id}
            role={t.kind === 'error' ? 'alert' : 'status'}
            data-testid={`toast-${t.kind}`}
            className={`rounded-lg border px-4 py-3 shadow-md text-sm flex gap-3 items-start ${
              t.kind === 'error' ? 'bg-rose-tint border-rose-ink/30 text-rose-ink' : 'bg-teal-tint border-teal/30 text-teal-dark'
            }`}
          >
            <div className="flex-1">
              <p>{t.message}</p>
              {t.requestId && <p className="mt-1 text-xs opacity-80">Request id: <code data-testid="toast-request-id">{t.requestId}</code></p>}
            </div>
            <button type="button" className="underline text-xs" onClick={() => dismiss(t.id)} aria-label="Dismiss notification">
              Dismiss
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}
