import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './index.css';
import { App } from './App';
import { env, loadRuntimeConfig } from './env';
import { createOidcClient } from './auth/client';
import { createMockClient } from './auth/mockClient';
import { initTelemetry } from './telemetry/telemetry';

async function start() {
  await loadRuntimeConfig();
  initTelemetry(env.otlpEndpoint);
  let authClient;
  if (env.mock) {
    // Mock mode (npm run dev:mock): fake sign-in and an in-browser API. Never part of a production build.
    const { worker } = await import('./mocks/browser');
    await worker.start({ onUnhandledRequest: 'bypass' });
    authClient = createMockClient();
  } else {
    authClient = createOidcClient();
  }
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App authClient={authClient} />
    </StrictMode>,
  );
}

void start();
