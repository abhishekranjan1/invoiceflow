// Takes screenshots of three screens served by `npm run dev:mock` (MSW mocks, no backend).
// Usage: node screenshots.mjs  (from web/: npm run screens). Output: web/docs/screens/.
import { spawn } from 'node:child_process';
import { chromium } from '@playwright/test';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const web = path.resolve(here, '../../web');
const out = path.join(web, 'docs', 'screens');
const port = process.env.SCREENS_PORT ?? '5199';
const base = `http://127.0.0.1:${port}`;

const dev = spawn('npx', ['vite', '--mode', 'mock', '--port', port, '--host', '127.0.0.1', '--strictPort'], { cwd: web, stdio: 'ignore' });
const stop = () => dev.kill('SIGTERM');
process.on('exit', stop);

async function waitUp() {
  for (let i = 0; i < 60; i++) {
    try { if ((await fetch(base)).ok) return; } catch { /* not up yet */ }
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error('dev server did not start');
}

try {
  await waitUp();
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1200, height: 900 } });
  await page.goto(`${base}/sign-in`);
  await page.getByTestId('sign-in').waitFor();
  await page.screenshot({ path: path.join(out, '01-sign-in.png') });

  await page.goto(`${base}/invoices?role=finance`);
  await page.getByTestId('invoice-row').first().waitFor();
  await page.screenshot({ path: path.join(out, '02-invoices.png') });

  await page.getByRole('link', { name: 'INV-1042' }).click();
  await page.getByTestId('reminder-step').first().waitFor();
  await page.screenshot({ path: path.join(out, '03-invoice-detail.png'), fullPage: true });

  const phone = await browser.newPage({ viewport: { width: 360, height: 780 } });
  await phone.goto(`${base}/disputes?role=finance`);
  await phone.getByTestId('dispute-row').first().waitFor();
  await phone.screenshot({ path: path.join(out, '04-disputes-360.png') });
  await browser.close();
} finally {
  stop();
}
