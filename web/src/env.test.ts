import { describe, expect, it } from 'vitest';
import { env, loadRuntimeConfig } from './env';

const json = (body: unknown, type = 'application/json') =>
  (async () => new Response(JSON.stringify(body), { headers: { 'content-type': type } })) as unknown as typeof fetch;

describe('loadRuntimeConfig', () => {
  it('overlays non-empty values and trims a trailing slash on the API base', async () => {
    await loadRuntimeConfig(json({ apiBaseUrl: 'https://api.test/', oidcAuthority: 'https://idp.test', oidcScope: '' }));
    expect(env.apiBaseUrl).toBe('https://api.test');
    expect(env.oidcAuthority).toBe('https://idp.test');
    expect(env.oidcScope).toBe('openid profile email'); // empty value ignored
  });

  it('keeps existing values when the file is not JSON (dev server fallback to index.html)', async () => {
    const before = { ...env };
    await loadRuntimeConfig(json({ apiBaseUrl: 'https://x.test' }, 'text/html'));
    expect(env).toEqual(before);
  });

  it('keeps existing values when the request fails', async () => {
    const before = { ...env };
    await loadRuntimeConfig((async () => { throw new Error('offline'); }) as unknown as typeof fetch);
    expect(env).toEqual(before);
  });
});
