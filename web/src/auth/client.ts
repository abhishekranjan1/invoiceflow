import { InMemoryWebStorage, UserManager, WebStorageStateStore } from 'oidc-client-ts';
import { env } from '../env';

export interface AuthUser {
  accessToken: string;
  name?: string;
}

/** What the app needs from an identity provider; the OIDC and mock implementations both satisfy it. */
export interface AuthClient {
  /** The signed-in user held in memory, or null. */
  getUser(): Promise<AuthUser | null>;
  /** Starts sign-in (a full-page redirect for OIDC). */
  signIn(returnTo: string): Promise<void>;
  /** Finishes the redirect on /auth/callback and says where to go next. */
  completeSignIn(): Promise<{ user: AuthUser; returnTo: string }>;
  signOut(): Promise<void>;
}

/** A flag (not a token) saying a sign-in happened in this tab, so a reload re-authenticates by redirect. */
const HINT_KEY = 'invoiceflow.signed-in';

export function hasSignInHint(): boolean {
  try {
    return window.sessionStorage.getItem(HINT_KEY) === '1';
  } catch {
    return false;
  }
}

function setHint(on: boolean): void {
  try {
    if (on) window.sessionStorage.setItem(HINT_KEY, '1');
    else window.sessionStorage.removeItem(HINT_KEY);
  } catch {
    /* sessionStorage can be blocked; the user then signs in by hand after a reload */
  }
}

export function createOidcClient(): AuthClient {
  const manager = new UserManager({
    authority: env.oidcAuthority,
    client_id: env.oidcClientId,
    redirect_uri: env.oidcRedirectUri,
    post_logout_redirect_uri: env.oidcPostLogoutRedirectUri || window.location.origin + '/',
    scope: env.oidcScope,
    response_type: 'code', // authorization code flow; oidc-client-ts always adds PKCE (S256)
    // Tokens live only in memory: gone on reload, never in localStorage.
    userStore: new WebStorageStateStore({ store: new InMemoryWebStorage() }),
    // The redirect leaves the page, so the short-lived PKCE state must survive it. It holds no token.
    stateStore: new WebStorageStateStore({ store: window.sessionStorage }),
    automaticSilentRenew: false, // re-authentication is by redirect only
    monitorSession: false,
  });
  const toUser = (u: { access_token: string; profile?: { name?: string } }): AuthUser => ({ accessToken: u.access_token, name: u.profile?.name });
  return {
    async getUser() {
      const u = await manager.getUser();
      return u && !u.expired ? toUser(u) : null;
    },
    async signIn(returnTo) {
      setHint(true);
      await manager.signinRedirect({ state: returnTo });
    },
    async completeSignIn() {
      const u = await manager.signinCallback();
      if (!u) throw new Error('Sign-in did not return a user.');
      const returnTo = typeof u.state === 'string' && u.state.startsWith('/') ? u.state : '/';
      return { user: toUser(u), returnTo };
    },
    async signOut() {
      setHint(false);
      await manager.removeUser();
      await manager.signoutRedirect();
    },
  };
}
