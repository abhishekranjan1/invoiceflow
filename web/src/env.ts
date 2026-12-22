// Configuration. Two layers, later wins:
//   1. Vite env (VITE_*): used by `npm run dev` and the tests; nothing here has a default URL.
//   2. /config.json: written by the web container at start from its WEB_* environment variables,
//      so one image works in every environment. Empty values in it are ignored.
const e = import.meta.env;

export type Env = {
  apiBaseUrl: string;
  oidcAuthority: string;
  oidcClientId: string;
  oidcRedirectUri: string;
  oidcPostLogoutRedirectUri: string;
  oidcScope: string;
  otlpEndpoint: string;
  mock: boolean;
};

export const env: Env = {
  apiBaseUrl: (e.VITE_API_BASE_URL ?? '').replace(/\/+$/, ''),
  oidcAuthority: e.VITE_OIDC_AUTHORITY ?? '',
  oidcClientId: e.VITE_OIDC_CLIENT_ID ?? '',
  oidcRedirectUri: e.VITE_OIDC_REDIRECT_URI ?? '',
  oidcPostLogoutRedirectUri: e.VITE_OIDC_POST_LOGOUT_REDIRECT_URI ?? '',
  oidcScope: e.VITE_OIDC_SCOPE ?? 'openid profile email',
  otlpEndpoint: e.VITE_OTEL_EXPORTER_OTLP_ENDPOINT ?? '',
  mock: e.MODE === 'mock',
};

type RuntimeConfig = Partial<Record<Exclude<keyof Env, 'mock'>, unknown>>;

/** Overlays /config.json onto env. Call once, before anything reads env. A missing or non-JSON
 *  file (dev server, tests) is not an error: the Vite values stay. */
export async function loadRuntimeConfig(fetchFn: typeof fetch = fetch): Promise<void> {
  if (env.mock) return;
  let cfg: RuntimeConfig;
  try {
    const res = await fetchFn('/config.json', { cache: 'no-store' });
    if (!res.ok || !(res.headers.get('content-type') ?? '').includes('json')) return;
    cfg = (await res.json()) as RuntimeConfig;
  } catch {
    return;
  }
  const keys = ['apiBaseUrl', 'oidcAuthority', 'oidcClientId', 'oidcRedirectUri', 'oidcPostLogoutRedirectUri', 'oidcScope', 'otlpEndpoint'] as const;
  for (const k of keys) {
    const v = cfg[k];
    if (typeof v === 'string' && v !== '') env[k] = k === 'apiBaseUrl' ? v.replace(/\/+$/, '') : v;
  }
}
