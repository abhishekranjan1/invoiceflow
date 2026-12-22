import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { configureApi } from '../api/client';
import { useMe } from '../api/queries';
import { permissionsFor, type Permissions } from '../lib/roles';
import { Spinner, ProblemNote } from '../ui/parts';
import { hasSignInHint, type AuthClient, type AuthUser } from './client';
import type { Me } from '../api/types';

type Status = 'loading' | 'anonymous' | 'authenticated';

interface AuthContextValue {
  status: Status;
  user: AuthUser | null;
  signIn: (returnTo?: string) => void;
  signOut: () => void;
  completeSignIn: () => Promise<string>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside <AuthProvider>');
  return ctx;
}

export function AuthProvider({ client, children }: { client: AuthClient; children: ReactNode }) {
  const [status, setStatus] = useState<Status>('loading');
  const [user, setUser] = useState<AuthUser | null>(null);
  const tokenRef = useRef<string | undefined>(undefined);
  const redirecting = useRef(false);

  const signIn = useCallback(
    (returnTo?: string) => {
      if (redirecting.current) return; // several failing calls must start one sign-in, not many
      redirecting.current = true;
      tokenRef.current = undefined;
      void client.signIn(returnTo ?? window.location.pathname + window.location.search).catch(() => {
        redirecting.current = false;
        setStatus('anonymous');
      });
    },
    [client],
  );

  useEffect(() => {
    configureApi({ getToken: () => tokenRef.current, onUnauthorized: () => signIn() });
  }, [signIn]);

  useEffect(() => {
    // The callback page finishes the sign-in itself.
    if (window.location.pathname === '/auth/callback') return;
    let live = true;
    void client.getUser().then((u) => {
      if (!live) return;
      if (u) {
        tokenRef.current = u.accessToken;
        setUser(u);
        setStatus('authenticated');
      } else if (hasSignInHint()) {
        signIn(); // reloaded after a sign-in: re-authenticate by redirect
      } else {
        setStatus('anonymous');
      }
    });
    return () => {
      live = false;
    };
  }, [client, signIn]);

  const completeSignIn = useCallback(async () => {
    const r = await client.completeSignIn();
    tokenRef.current = r.user.accessToken;
    setUser(r.user);
    setStatus('authenticated');
    return r.returnTo;
  }, [client]);

  const signOut = useCallback(() => {
    tokenRef.current = undefined;
    setUser(null);
    setStatus('anonymous');
    void client.signOut();
  }, [client]);

  const value = useMemo(() => ({ status, user, signIn, signOut, completeSignIn }), [status, user, signIn, signOut, completeSignIn]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

interface Session {
  me: Me;
  permissions: Permissions;
}
const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const s = useContext(SessionContext);
  if (!s) throw new Error('useSession must be used inside <RequireAuth>');
  return s;
}

/** Renders children only for a signed-in user whose identity (GET /api/v1/me) has loaded. */
export function RequireAuth({ children }: { children: ReactNode }) {
  const { status } = useAuth();
  const loc = useLocation();
  const me = useMe(status === 'authenticated');
  const permissions = useMemo(() => permissionsFor(me.data?.roles), [me.data]);

  if (status === 'loading') return <Spinner label="Signing in" />;
  if (status === 'anonymous') return <Navigate to="/sign-in" replace state={{ from: loc.pathname + loc.search }} />;
  if (me.isPending) return <Spinner label="Loading your profile" />;
  if (me.isError) return <div className="p-6"><ProblemNote error={me.error} onRetry={() => void me.refetch()} /></div>;
  return <SessionContext.Provider value={{ me: me.data, permissions }}>{children}</SessionContext.Provider>;
}
