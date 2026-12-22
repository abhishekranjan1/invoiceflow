import { render } from '@testing-library/react';
import { QueryClient } from '@tanstack/react-query';
import { App } from '../App';
import type { AuthClient } from '../auth/client';

export function fakeAuth(role: string | null, overrides: Partial<AuthClient> = {}): AuthClient & { signIn: ReturnType<typeof vi.fn> } {
  return {
    getUser: async () => (role ? { accessToken: `mock.${role}`, name: 'Test' } : null),
    signIn: vi.fn(async () => undefined),
    completeSignIn: async () => ({ user: { accessToken: `mock.${role ?? 'viewer'}` }, returnTo: '/' }),
    signOut: vi.fn(async () => undefined),
    ...overrides,
  } as AuthClient & { signIn: ReturnType<typeof vi.fn> };
}

/** Renders the whole app at a path, signed in with the given role (or signed out when null). */
export function renderApp(path: string, role: string | null = 'finance', auth: AuthClient = fakeAuth(role)) {
  window.history.pushState({}, '', path);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return { auth, ...render(<App authClient={auth} queryClient={queryClient} />) };
}
