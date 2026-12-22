import { describe, expect, it } from 'vitest';
import { http, HttpResponse } from 'msw';
import { server } from '../mocks/server';
import { api, configureApi } from '../api/client';
import { ApiError } from '../lib/problem';

describe('api client', () => {
  it('sends bearer token, traceparent, Idempotency-Key and If-Match', async () => {
    let seen: Headers | undefined;
    server.use(http.post('*/api/v1/probe', ({ request }) => { seen = request.headers; return HttpResponse.json({ ok: true }); }));
    configureApi({ getToken: () => 'tok123', onUnauthorized: () => undefined });
    await api.post('/api/v1/probe', { body: { a: 1 }, idempotencyKey: 'key-1', ifMatch: '"v3"' });
    expect(seen?.get('authorization')).toBe('Bearer tok123');
    expect(seen?.get('idempotency-key')).toBe('key-1');
    expect(seen?.get('if-match')).toBe('"v3"');
    expect(seen?.get('traceparent')).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-0[01]$/);
  });

  it('turns problem+json into ApiError with detail and request id, and calls onUnauthorized on 401', async () => {
    let unauthorized = 0;
    configureApi({ getToken: () => undefined, onUnauthorized: () => { unauthorized++; } });
    server.use(http.get('*/api/v1/probe', () => HttpResponse.json(
      { type: 'x', title: 'Unauthorized', status: 401, detail: 'Token expired.', request_id: 'req_9' },
      { status: 401, headers: { 'Content-Type': 'application/problem+json' } })));
    const err = await api.get('/api/v1/probe').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).requestId).toBe('req_9');
    expect((err as ApiError).message).toBe('Token expired.');
    expect(unauthorized).toBe(1);
  });

  it('reports a network failure as a problem, not a crash', async () => {
    server.use(http.get('*/api/v1/probe', () => HttpResponse.error()));
    const err = await api.get('/api/v1/probe').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(0);
  });
});
