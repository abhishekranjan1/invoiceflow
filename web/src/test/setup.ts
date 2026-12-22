import '@testing-library/jest-dom/vitest';
import { afterAll, afterEach, beforeAll } from 'vitest';
import { cleanup } from '@testing-library/react';
import { server } from '../mocks/server';
import { resetMock } from '../mocks/handlers';

// jsdom's AbortSignal is not the one Node's fetch expects, so tests drop the signal (it only cancels).
beforeAll(() => {
  server.listen({ onUnhandledRequest: 'error' });
  const mswFetch = globalThis.fetch;
  globalThis.fetch = (input, init) => mswFetch(input, init ? { ...init, signal: undefined } : init);
});
afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetMock();
  sessionStorage.clear();
  window.history.pushState({}, '', '/');
});
afterAll(() => server.close());
