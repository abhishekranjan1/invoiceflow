// All configuration comes from Vite env (baked at build time). Nothing here has a default URL.
const e = import.meta.env;

export const env = {
  apiBaseUrl: (e.VITE_API_BASE_URL ?? '').replace(/\/+$/, ''),
  oidcAuthority: e.VITE_OIDC_AUTHORITY ?? '',
  oidcClientId: e.VITE_OIDC_CLIENT_ID ?? '',
  oidcRedirectUri: e.VITE_OIDC_REDIRECT_URI ?? '',
  oidcPostLogoutRedirectUri: e.VITE_OIDC_POST_LOGOUT_REDIRECT_URI ?? '',
  oidcScope: e.VITE_OIDC_SCOPE ?? 'openid profile email',
  otlpEndpoint: e.VITE_OTEL_EXPORTER_OTLP_ENDPOINT ?? '',
  mock: e.MODE === 'mock',
} as const;
