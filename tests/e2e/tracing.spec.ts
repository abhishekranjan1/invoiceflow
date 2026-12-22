import { expect, test } from '@playwright/test';
import { requireRole, signIn } from './helpers';
import { openInvoice } from './support';

// One trace should follow a click from the browser through the gateway to the services. The web
// web container must run with WEB_OTEL_EXPORTER_OTLP_ENDPOINT (see deploy/compose/env.example) and the
// collector must allow the web origin; the test then reads the trace back from Tempo.
const tempo = process.env.E2E_TEMPO_URL ?? 'http://127.0.0.1:3200';

type Span = { spanId: string; name: string };
type Batch = { resource: { attributes: { key: string; value: { stringValue?: string } }[] }; scopeSpans: { spans: Span[] }[] };

async function servicesOf(request: import('@playwright/test').APIRequestContext, traceId: string): Promise<Map<string, string[]>> {
  const res = await request.get(`${tempo}/api/traces/${traceId}`);
  if (!res.ok()) return new Map();
  const body = (await res.json()) as { batches?: Batch[] };
  const out = new Map<string, string[]>();
  for (const b of body.batches ?? []) {
    const name = b.resource.attributes.find((a) => a.key === 'service.name')?.value.stringValue ?? '?';
    for (const s of b.scopeSpans.flatMap((x) => x.spans)) out.set(name, [...(out.get(name) ?? []), s.name]);
  }
  return out;
}

test('a click in the browser becomes one trace across web, gateway and services', async ({ page, request }) => {
  requireRole('viewer');
  const exported: string[] = [];
  page.on('request', (r) => { if (r.url().endsWith('/v1/traces')) exported.push(r.url()); });
  await signIn(page, 'viewer');
  await openInvoice(page, 'INV-1042');
  await expect(page.getByTestId('reminder-timeline')).toBeVisible();
  // The browser batches spans; give it a moment to send them.
  await expect.poll(() => exported.length, { timeout: 30_000 }).toBeGreaterThan(0);

  // Find a recent trace that the web app started.
  let found: Map<string, string[]> | undefined;
  await expect.poll(async () => {
    const search = await request.get(`${tempo}/api/search`, { params: { tags: 'service.name=invoiceflow-web', limit: '20', start: String(Math.floor(Date.now() / 1000) - 600), end: String(Math.floor(Date.now() / 1000) + 60) } });
    const traces = ((await search.json()) as { traces?: { traceID: string }[] }).traces ?? [];
    for (const t of traces) {
      const svc = await servicesOf(request, t.traceID);
      if (svc.has('invoiceflow-web') && svc.has('gateway') && (svc.has('invoice') || svc.has('dispute') || svc.has('collections'))) { found = svc; return true; }
    }
    return false;
  }, { timeout: 60_000, intervals: [2000] }).toBe(true);
  expect([...found!.keys()]).toEqual(expect.arrayContaining(['invoiceflow-web', 'gateway']));
  expect(found!.get('invoiceflow-web')!.some((n) => n.startsWith('ui.') || n.includes('GET'))).toBe(true);
});
