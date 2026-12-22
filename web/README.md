# InvoiceFlow web

React 18, TypeScript (strict), Vite, React Router, TanStack Query, Tailwind CSS, react-hook-form with zod.
The UI talks only to the gateway (`/api/v1/...`).

```
npm ci
cp .env.example .env.local      # set the VITE_* values
npm run dev                     # real gateway and Dex
npm run dev:mock                # MSW mocks and a fake sign-in; add ?role=viewer|finance|admin|collections_agent
npm run lint && npm run typecheck && npm test && npm run build
npm run gen:api                 # regenerate src/api/generated/* from ../api/openapi/*.yaml
npm run screens                 # screenshots of the mock app into docs/screens (needs tests/e2e installed)
```

- **Auth:** OIDC authorization code flow with PKCE (`oidc-client-ts`). The user (and so the access token) is held in an in-memory store, never in localStorage; only the short-lived PKCE state uses `sessionStorage` because it must survive the redirect. After a reload, a session-storage flag (no token) makes the app re-authenticate by redirect. A 401 starts sign-in again.
- **Configuration:** the web container writes `/config.json` at start from its `WEB_*` variables and the app loads it before starting (`src/env.ts`), so one image serves every environment. `VITE_*` (see `.env.example`) is used only by `npm run dev` and the tests. Everything is public, so none may be a secret.
- **Mutations** send `Idempotency-Key` (one UUID per attempt) and `If-Match` (the ETag of the dispute being changed).
- **Telemetry:** a span per user action and per API call, `traceparent` on every request; exported over OTLP/HTTP only when `WEB_OTEL_EXPORTER_OTLP_ENDPOINT` (or `VITE_` in dev) is set.
- **Tests:** Vitest + Testing Library + MSW (`src/mocks` is also what `dev:mock` serves); Playwright e2e lives in `../tests/e2e` and runs against the live stack.
