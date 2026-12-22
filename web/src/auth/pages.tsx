import { useEffect, useRef, useState } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from './AuthProvider';
import { ProblemNote, Spinner } from '../ui/parts';

export function SignInPage() {
  const { status, signIn } = useAuth();
  const loc = useLocation();
  const from = (loc.state as { from?: string } | null)?.from ?? '/';
  if (status === 'authenticated') return <Navigate to={from} replace />;
  return (
    <main className="min-h-screen grid place-items-center p-4">
      <div className="bg-card border border-line rounded-2xl p-8 w-full max-w-sm text-center" data-testid="sign-in">
        <h1 className="font-heading text-3xl mb-1">InvoiceFlow</h1>
        <p className="text-ink-soft mb-6 text-sm">Invoices, disputes and reminders in one calm place.</p>
        <button type="button" className="btn-primary w-full" data-testid="sign-in-button" onClick={() => signIn(from)} disabled={status === 'loading'}>
          Sign in
        </button>
      </div>
    </main>
  );
}

/** /auth/callback: finishes the authorization code exchange, then returns to where the user was. */
export function CallbackPage() {
  const { completeSignIn } = useAuth();
  const navigate = useNavigate();
  const [error, setError] = useState<unknown>(null);
  const started = useRef(false); // the code can be exchanged once; StrictMode runs effects twice in dev
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    completeSignIn().then((to) => navigate(to, { replace: true }), setError);
  }, [completeSignIn, navigate]);

  if (error) {
    return (
      <main className="min-h-screen grid place-items-center p-4">
        <div className="max-w-md w-full space-y-3">
          <ProblemNote error={error} />
          <a href="/sign-in">Back to sign in</a>
        </div>
      </main>
    );
  }
  return <main className="p-6"><Spinner label="Finishing sign-in" /></main>;
}
