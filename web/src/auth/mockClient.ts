import type { AuthClient, AuthUser } from './client';

const ROLE_KEY = 'invoiceflow.mock-role';
const roles = ['finance', 'collections_agent', 'viewer', 'admin'];

/** Mock sign-in for `npm run dev:mock`: the token is `mock.<role>`, which the MSW handlers read. */
export function createMockClient(): AuthClient {
  const fromUrl = new URLSearchParams(window.location.search).get('role');
  if (fromUrl && roles.includes(fromUrl)) sessionStorage.setItem(ROLE_KEY, fromUrl);
  const user = (): AuthUser | null => {
    const role = sessionStorage.getItem(ROLE_KEY);
    return role ? { accessToken: `mock.${role}`, name: 'Mock user' } : null;
  };
  return {
    getUser: async () => user(),
    signIn: async (returnTo) => {
      if (!sessionStorage.getItem(ROLE_KEY)) sessionStorage.setItem(ROLE_KEY, 'finance');
      window.location.assign(returnTo);
    },
    completeSignIn: async () => ({ user: user() ?? { accessToken: 'mock.finance' }, returnTo: '/' }),
    signOut: async () => {
      sessionStorage.removeItem(ROLE_KEY);
      window.location.assign('/sign-in');
    },
  };
}
