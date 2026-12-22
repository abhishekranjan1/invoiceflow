import { defineConfig, devices } from '@playwright/test';

// E2E runs against the live stack: the web container (make web-up) and the gateway behind it.
// E2E_BASE_URL is the web origin; E2E_USERS_* come from the Dex static users (see README).
export default defineConfig({
  testDir: '.',
  testMatch: /.*\.spec\.ts/,
  timeout: 30_000,
  retries: 0,
  // One stack, shared data: specs reset and change it, so they run one at a time.
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  use: {
    baseURL: process.env.E2E_BASE_URL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});
