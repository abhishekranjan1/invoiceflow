/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// The MSW service worker script is only served in mock mode (dev:mock); it never ships in a build.
export default defineConfig(({ mode }) => ({
  plugins: [react()],
  publicDir: mode === 'mock' ? 'public-mock' : false,
  server: { port: 5173 },
  build: { sourcemap: false },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    restoreMocks: true,
    // Node's fetch needs an absolute URL; MSW matches on the path only.
    env: { VITE_API_BASE_URL: 'http://gateway.test' },
  },
}));
