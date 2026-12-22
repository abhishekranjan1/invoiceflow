# InvoiceFlow: design

Status: draft 1, 2026-12-20. Nothing is built yet. Open questions are in section 16.

InvoiceFlow is the sample application for SFOS.ai demos. It is a small but production-grade invoice management system: Go microservices, a React web UI, and the cross-cutting machinery a real client would expect (tracing, structured logs, security, error handling, retries). Its second job is to be a good *target* for SFOS agents: easy to read, easy to change in one place, with real tests and a real CI pipeline.

## 1. Goals and non-goals

**Goals**
1. Run the eight-step demo script end to end, with real code, real tests and a real pipeline behind every step.
2. Look and behave like a real service estate: five services, a message broker, a database per service, full telemetry.
3. Make the demo change (pause reminders for disputed invoices) land in a small, reviewable diff in one service plus the UI, so the Coding Agent's pull request is easy to follow.
4. Be a credible reference for a client's engineering lead: nothing in it is a shortcut they would not accept in production.

**Non-goals**
- Real payments, real email delivery, real tax or ledger logic.
- Multi-region, sharding, or very high throughput.
- A second UI (mobile, admin console). The SFOS console is a separate project.

## 2. The demo story, mapped to the app

| Demo step | What the app must provide |
|---|---|
| 1. Rough Jira ticket | A repo with a plain README, service docs and ADRs, so the Planner Agent can read the system. Jira project key `INV`. |
| 2. Feature plan | Clear service boundaries. Collections, Disputes and Invoice are separate, so the plan names the right one. |
| 3. Tech design, cost, ETA | A small seam in Collections (the reminder policy chain, section 7.3) so the design points at one place. Queued reminders exist in the database, so "including reminders already queued" is a real design question. |
| 4. Pull request | Unit tests per package, table-driven, fast. UI invoice screen with a reminder timeline. |
| 5. Review decision | `CODEOWNERS` and risk tiers per path (section 14) so "safe to merge" or "ask a reviewer" is a policy decision, not a guess. |
| 6. Build | GitHub Actions workflow with a `workflow_dispatch` trigger the Build Agent can call. |
| 7. Verify across services | A cross-service integration suite (`tests/integration`) with a controllable clock and a run-now endpoint for reminder runs. |
| 8. Schedule deployment | Container images, Kustomize overlays and a `staging` and `production` environment, so there is something to schedule. |
| Future: browser QA | Playwright suite in `web/e2e`, using stable `data-testid` attributes. |
| Future: context | `docs/` holds ADRs, service READMEs and a glossary, which is what a context layer would index. |

**The baseline must not contain the feature.** The repo ships in the "before" state: Atlas Supply has two overdue invoices (`INV-1041`, `INV-1042`), `INV-1042` has an open dispute, and Collections reminds the customer about both. The dispute data and events already exist; Collections just ignores them.

## 3. Architecture overview

```mermaid
flowchart LR
  subgraph Browser
    UI[React SPA]
  end
  UI -->|HTTPS, JWT| GW[gateway]
  GW --> INV[invoice-service]
  GW --> DSP[dispute-service]
  GW --> COL[collections-service]
  COL -->|HTTP: invoice, customer| INV
  COL -.->|HTTP: dispute status<br/>(added by the demo change)| DSP
  COL -->|events| BUS[(NATS JetStream)]
  INV -->|events| BUS
  DSP -->|events| BUS
  BUS --> COL
  BUS --> NTF[notification-service]
  COL -->|command: send reminder| BUS
  NTF -->|SMTP| MAIL[Mailpit]
  INV --- PG1[(invoice db)]
  DSP --- PG2[(dispute db)]
  COL --- PG3[(collections db)]
  NTF --- PG4[(notification db)]
  GW & INV & DSP & COL & NTF -->|OTLP| OC[OTel Collector]
  OC --> TEMPO[Tempo] & PROM[Prometheus] & LOKI[Loki]
  TEMPO & PROM & LOKI --> GRAF[Grafana]
```

### Services

| Service | Owns | Notes |
|---|---|---|
| `gateway` | Edge: TLS termination (in cluster, ingress does it), JWT validation, rate limiting, request IDs, routing, response shaping for the UI | No business data and no database. Stateless. |
| `invoice-service` | Customers, invoices, line items, payments, invoice status | Source of truth for balance. Emits `invoice.*` and `payment.*` events. |
| `dispute-service` | Disputes, notes, outcomes, audit trail | Finance works here. Emits `dispute.opened`, `dispute.resolved`. |
| `collections-service` | Reminder schedule, reminder runs, suppression and holds | The service the demo change lands in. |
| `notification-service` | Rendering and sending messages, delivery records | Sends email through SMTP (Mailpit locally). Makes reminders visible during the demo. |

Five services is deliberate: enough to be a real estate and to make "verify across services" mean something, few enough to explain in a minute.

### Communication rules
- **Queries between services: HTTP and JSON**, with the OpenAPI contract checked in. Short timeouts, retries only where safe (section 9).
- **State changes other services care about: events** on NATS JetStream, published through a **transactional outbox** so a database commit and its event can never disagree.
- **Commands to one consumer** (for example "send this reminder") are also messages, on a work-queue stream, so a slow mail server never blocks Collections.
- **No shared databases.** Each service has its own database (own role, own credentials). Cross-service data is copied by event or fetched by API, never joined.
- **Decision rule:** if the caller needs the answer now to proceed, call the API. If others merely need to know, publish an event.

## 4. Technology decisions

Each is recorded as an ADR in `docs/adr/` when the repo is created. Reasons are short on purpose.

| Area | Choice | Why |
|---|---|---|
| Language | Go 1.23 or newer | Required by the brief. `log/slog` and the enhanced `net/http` router are in the standard library. |
| HTTP | Standard library `net/http` with `ServeMux` patterns | Fewer dependencies, easy for an agent to read. Middleware is plain `func(http.Handler) http.Handler`. |
| API contract | OpenAPI 3.1, written first; Go server types and interfaces generated with `oapi-codegen`; TypeScript client types with `openapi-typescript` | One source of truth for JSON shapes. UI and services cannot drift. |
| Events contract | CloudEvents 1.0 envelope, JSON payload, JSON Schema per event type in `api/events/` | Standard envelope carries id, type, time, source and trace context. |
| Database | PostgreSQL 16, one logical database per service | Mature, relational, good fit for money and state machines. |
| Data access | `pgx` v5 plus `sqlc` (SQL written by hand, Go code generated) | Type-safe, no ORM magic, reviewable SQL. |
| Migrations | `golang-migrate`, run by a one-shot job, not at service start | Safe in production, clear in the pipeline. |
| Broker | NATS JetStream | One small binary, durable streams, work queues, dead-letter via max deliveries. Kafka would be heavier than a demo needs; the event layer is behind an interface so it can be swapped. |
| Config | Environment variables, parsed once into a typed struct, validated at start | Twelve-factor. Secrets come from the environment or a mounted secret, never from the repo. |
| Logging | `log/slog` JSON handler, wrapped to add trace id, span id, request id and baggage fields | Standard library, no logging framework to defend. |
| Telemetry | OpenTelemetry SDK (traces, metrics, logs correlation), OTLP to an OTel Collector; Tempo, Prometheus, Loki, Grafana | Open standard. Grafana dashboards ship in the repo. |
| Validation | `go-playground/validator` for DTO rules, plus domain invariants in domain code | Two layers: shape at the edge, meaning in the domain. |
| Identity | OpenID Connect. Demo identity provider: Dex with static users. Production: any OIDC provider | Light to run, standard protocol, so a client can swap in their own. |
| Retry and resilience | `cenkalti/backoff` for backoff, `sony/gobreaker` for circuit breaking, both wrapped in `pkg/platform/resilience` | Small, well known. |
| Web UI | React 18, TypeScript (strict), Vite, React Router, TanStack Query, Tailwind CSS with shadcn/ui, `react-hook-form` with `zod` | Common, readable, fast to build and to test. |
| UI tests | Vitest and Testing Library for components, MSW for API mocks, Playwright for end to end | Playwright is also the base for the "browser QA" future capability. |
| Containers | Multi-stage Dockerfile per service, distroless static base, non-root, read-only filesystem | Small attack surface. |
| Local environment | Docker Compose with everything above plus Mailpit | One command to a full demo. |
| Cluster deploy | Kustomize base plus `staging` and `production` overlays | Gives the Release Agent real environments to schedule against. |
| CI | GitHub Actions: lint, vet, unit tests with race detector, `govulncheck`, `gosec`, image build and scan (Trivy), integration suite, web build and tests | The "team's existing CI pipeline" in the script. |
| Monorepo | One repository, Go workspace (`go.work`) with a module per service plus `pkg/platform` | One PR can span service and UI, which the demo needs. Services still build and deploy independently. |

### Why not the alternatives
- **gRPC between services:** better typing, but harder to read in a demo and to call from `curl`. OpenAPI gives typed contracts and a browser-friendly gateway.
- **Kafka:** more capable, much heavier. Out of proportion for five services.
- **A web framework (Gin, Echo):** adds a dependency and its own conventions. The standard router now covers method and path patterns.
- **An ORM:** hides SQL from reviewers, which is the opposite of what the demo needs.

## 5. Repository layout

```
invoiceflow/
  README.md
  go.work
  Makefile                     # make up, test, lint, gen, e2e, seed
  CODEOWNERS
  api/
    openapi/                   # one spec per service + gateway
    events/                    # JSON Schema per event type
  pkg/platform/                # cross-cutting only; no domain types
    logx/  otelx/  httpx/  errx/  authx/  resilience/
    eventbus/  outbox/  idempotency/  clock/  config/  health/
  services/
    gateway/  invoice/  dispute/  collections/  notification/
      cmd/<name>/main.go
      internal/
        domain/                # entities, value objects, rules; no I/O
        app/                   # use cases; talk to ports only
        ports/                 # interfaces: repositories, clients, publishers
        adapters/
          http/                # handlers, DTOs, mappers
          postgres/            # sqlc queries, repositories
          events/              # publishers and consumers
          clients/             # typed HTTP clients for other services
      migrations/  queries/  Dockerfile  README.md
  web/                         # React app
    src/ (features/, components/, api/, auth/, telemetry/)
    e2e/                       # Playwright
  tests/integration/           # cross-service tests (compose-based)
  deploy/
    compose/                   # docker-compose.yml, otel, grafana, dex, mailpit
    k8s/                       # base + overlays/{staging,production}
  .github/workflows/
  docs/
    DESIGN.md  adr/  glossary.md  runbooks/
```

`pkg/platform` holds only cross-cutting code. Domain types are never shared between services; each service has its own view of an invoice or dispute, populated from the contract.

## 6. Inside a service

Hexagonal layering, kept light:

- `domain`: entities, value objects and rules. No imports of HTTP, SQL or the broker. Fully unit-testable.
- `app`: one use case per file (`PauseReminders`, `RunDueReminders`). Takes `context.Context`, depends on `ports` interfaces.
- `adapters`: the edges. HTTP handlers map DTOs to commands and back; Postgres repositories map rows to domain objects; clients and consumers do the same for other services.

**Object mapping is explicit.** Three model families per service, never reused across layers:

| Layer | Type | Example |
|---|---|---|
| Wire (HTTP, events) | generated DTOs | `InvoiceResponse` |
| Domain | entities and value objects | `Invoice`, `Money` |
| Storage | sqlc row structs | `InvoiceRow` |

Mappers are small, pure functions with table-driven tests. No reflection-based auto-mapping.

## 7. Service designs

### 7.1 invoice-service

Entities: `Customer`, `Invoice` (with `LineItem`s), `Payment`, `Credit`.

Invoice states: `draft` → `open` → `partially_paid` → `paid`, with `void` from `draft` or `open`. *Overdue* is **derived** (`status in (open, partially_paid)` and `due_date < today`), not stored, so it can never go stale.

Money is an integer in minor units plus an ISO 4217 currency: `{"amount": 125000, "currency": "USD"}`. No floating point anywhere.

Key endpoints (all under `/v1`):
- `GET /invoices?customer_id=&status=&overdue=&cursor=&limit=`
- `GET /invoices/{id}`, `POST /invoices`, `POST /invoices/{id}/void`
- `POST /invoices/{id}/payments`
- `GET /customers/{id}`, `GET /customers?query=`

Events out: `invoice.issued`, `invoice.paid`, `invoice.voided`, `payment.recorded`.

Events in: `dispute.resolved`. `settled` credits the dispute's `credit`, `upheld` credits the whole disputed `amount`, `rejected` credits nothing. A `Credit` (`crd_...`, one per dispute) lowers the balance (total - payments - credits, never negative); it is cut to the remaining balance, a zero balance makes the invoice `paid`, and a `void` or draft invoice ignores it. Delivery is idempotent through the inbox and a unique `(tenant_id, dispute_id)`.

### 7.2 dispute-service

Entity: `Dispute` (one active dispute per invoice), with `DisputeNote`s and an append-only audit trail.

States: `open` → `under_review` → `resolved`. Outcome on resolve: `upheld` (customer is right, invoice is credited or voided), `rejected` (invoice stands), or `settled` (partial credit).

Key endpoints:
- `POST /invoices/{invoiceId}/disputes`, `GET /disputes/{id}`
- `POST /disputes/{id}/notes`, `POST /disputes/{id}/resolve`
- `GET /invoices/{invoiceId}/dispute-status` returns `{"invoice_id": "...", "state": "none | open | under_review | resolved", "dispute_id": "..."}`. This is the lookup Collections will use after the demo change. It exists in the baseline.

Events out: `dispute.opened`, `dispute.resolved` (with outcome). Both are in the baseline.

### 7.3 collections-service

This is the service the demo change touches, so its shape matters most.

Entities:
- `ReminderPlan`, one per overdue invoice: the invoice id, the next step number, the next send time.
- `Reminder`, one per step: `scheduled` → `sending` → `sent`, or `suppressed` (with a reason), or `failed`.

Cadence ladder (configurable): friendly reminder at 1 day overdue, firm at 7, final at 14, then stop and flag for a person.

Flow:
1. On `invoice.issued`, the plan is created. A daily scan finds invoices that have just become overdue.
2. The **runner** wakes on an interval, leases due reminders with `SELECT ... FOR UPDATE SKIP LOCKED` (so two replicas never send the same one), and for each runs the **policy chain**.
3. If every policy allows, the runner publishes a `send-reminder` command and marks the reminder `sending`; the notification service sends the mail and replies with `reminder.delivered` or `reminder.failed`.

**The seam:** the policy chain.

```go
// ports
type ReminderPolicy interface {
    Evaluate(ctx context.Context, r domain.Reminder) (Decision, error)
}
// Decision is Allow, or Suppress{Reason, ResumeWhen}
```

The baseline chain has two policies: `InvoiceStillOwedPolicy` (balance greater than zero, not void) and `BusinessHoursPolicy`. The demo change adds a third, `DisputePolicy`, which asks `dispute-service` for the dispute status and suppresses with reason `invoice_disputed`. Because policies run **at send time**, reminders that were queued before the dispute opened are covered too. That is the answer to the "already queued" question in step 3 of the script.

The change also needs, in this service only:
- A consumer for `dispute.resolved`: re-evaluate the plan. If a balance remains, schedule **one** catch-up reminder at the next send window, using the correct step. It must not burst out every reminder that was missed.
- A `suppressed` reminder shows its reason through the API, so the invoice screen can render "Paused: disputed".
- Fail-safe rule: if the dispute lookup fails after retries, the reminder is **deferred, not sent** (never remind a customer about a disputed invoice by accident). The decision is logged and counted.

Key endpoints:
- `GET /invoices/{invoiceId}/reminders` (timeline for the UI)
- `POST /admin/reminder-runs` (run now; role `admin` only; the demo and the integration tests use it)
- `GET /reminder-plans?status=`

### 7.4 notification-service

Consumes `send-reminder` commands, renders a template (Go `html/template`, text and HTML parts), sends over SMTP, records a `Delivery` row, and emits `reminder.delivered` or `reminder.failed`. Idempotent on the command id, so a redelivered command never sends twice. Locally, mail lands in Mailpit, so a presenter can open an inbox and show exactly who was reminded.

### 7.5 gateway

Validates the JWT (issuer, audience, expiry, signature via cached JWKS), applies per-user and per-IP rate limits, sets or accepts `X-Request-Id`, strips any inbound identity headers, forwards the user context to services, and routes `/api/v1/...`. It also exposes one aggregate for the invoice screen (`GET /api/v1/invoice-view/{id}`: invoice, customer, dispute status and reminder timeline in one call), built with parallel calls and a partial-result policy (a failed section is reported as unavailable instead of failing the whole page).

## 8. Cross-cutting concerns

All of this lives in `pkg/platform` and is wired once in each `main.go`, so a service author cannot forget it.

### 8.1 Request pipeline (HTTP middleware order, outermost first)
1. **Recover**: turns a panic into a 500 problem response and logs the stack.
2. **Telemetry**: `otelhttp` span, W3C `traceparent` and `baggage` extracted from the request.
3. **Request context**: request id (from header or new), correlation id, tenant, attached to context and to baggage.
4. **Access log**: one structured line per request on completion.
5. **Security headers and CORS** (gateway).
6. **Rate limit** (gateway).
7. **Authentication**: verify token, build `Principal`.
8. **Authorization**: route policy (role or scope) checked before the handler.
9. **Body limits, content-type check, strict JSON decode.**
10. Handler.

### 8.2 Logging
- `slog` JSON to stdout, one line per event, UTC RFC 3339 timestamps.
- Every line carries: `service`, `version`, `env`, `trace_id`, `span_id`, `request_id`, `correlation_id`, `tenant_id`, and `user_id` when known. A slog handler wrapper reads these from `context.Context`, so call sites just write `log.InfoContext(ctx, "reminder suppressed", "invoice_id", id, "reason", reason)`.
- Levels: `debug` off by default; `info` for business events and request completion; `warn` for retried or degraded work; `error` only when someone should look.
- **Never logged:** tokens, passwords, full email addresses (masked), card or bank data. A redaction handler masks keys by name (`authorization`, `password`, `token`, `secret`, `email`).
- Logs reach Loki through the collector. The trace id in each line links to Tempo.

### 8.3 Baggage and trace propagation
- W3C Trace Context (`traceparent`, `tracestate`) and W3C **Baggage** (`baggage`) are propagated on every outbound HTTP call, and as CloudEvents extension attributes and NATS headers on every event, so one trace spans browser, gateway, services and the broker.
- Baggage keys (a small, documented allow-list): `tenant.id`, `user.id`, `request.id`, `correlation.id`, `feature.flag.set`. Baggage is **never** trusted for authorization, and is size-limited and stripped of unknown keys at the gateway.
- An OTel span processor copies selected baggage entries onto every span as attributes, so traces can be searched by tenant or user.
- The browser sends `traceparent` too (OTel web SDK), so the first span starts in the UI.

### 8.4 Metrics
RED metrics on every route (rate, errors, duration), runtime and database pool metrics, broker lag, plus business metrics:
`invoiceflow_reminders_sent_total`, `invoiceflow_reminders_suppressed_total{reason}`, `invoiceflow_disputes_open`, `invoiceflow_outbox_pending`. The `suppressed{reason="invoice_disputed"}` counter is what proves the demo change in Grafana.

### 8.5 Health and lifecycle
`/livez` (process is up), `/readyz` (database and broker reachable), `/startupz`. Graceful shutdown on SIGTERM: stop accepting, drain in-flight requests and consumers within a deadline, flush telemetry. Every outbound call and every handler has a context deadline.

### 8.6 Centralized errors and exceptions
One package, `errx`, defines `AppError`:

```go
type AppError struct {
    Code      string // stable machine code, e.g. "invoice.not_found"
    Kind      Kind   // NotFound, Invalid, Conflict, Unauthenticated, Forbidden, Unavailable, Internal
    Message   string // safe for the client
    Details   []FieldError
    Retryable bool
    cause     error  // wrapped, never sent to the client
}
```

- Domain and app code return `AppError`s (or wrap with `%w`). Adapters never invent HTTP codes.
- **One** place maps errors to responses: the error middleware turns `Kind` into a status and writes **RFC 9457 `application/problem+json`**:

```json
{
  "type": "https://docs.invoiceflow.example/errors/invoice.not_found",
  "title": "Invoice not found",
  "status": 404,
  "code": "invoice.not_found",
  "detail": "No invoice with id inv_01J...",
  "instance": "/v1/invoices/inv_01J...",
  "request_id": "req_...",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736"
}
```
- Validation failures return 422 with an `errors` array of `{field, code, message}`.
- Unknown errors become a generic 500 (no internals leaked); the full error and stack are logged with the trace id.
- A panic is an error: recovered, logged, counted, returned as 500.
- Errors from downstream services are translated at the client adapter boundary (a 404 from Disputes becomes a typed domain result, a 503 becomes `Unavailable` and `Retryable`), so upstream layers never parse another service's error body.
- The same `Code` catalogue is documented in `docs/errors.md` and in the OpenAPI spec.

### 8.7 JSON input and output
- **Strict input:** `Content-Type: application/json` required; body size capped (1 MiB default); `DisallowUnknownFields`; trailing data rejected; one decode helper (`httpx.DecodeJSON`) used everywhere.
- **Naming:** `snake_case` fields; timestamps RFC 3339 UTC; dates `YYYY-MM-DD`; ids are prefixed ULIDs (`inv_01J...`, readable in logs and safe to expose); enums are lowercase strings; money as in 7.1; no `null` for empty collections (always `[]`).
- **Envelopes:** single resources returned bare; lists as `{"items": [...], "next_cursor": "..."}` with cursor pagination.
- **Concurrency:** `ETag` on resources and `If-Match` on updates (412 on mismatch).
- **Idempotency:** `Idempotency-Key` header on every `POST` that creates or changes state; the key and response are stored for 24 hours, a repeat returns the original response.
- **Versioning:** `/v1` in the path; additive changes only inside a version.
- **Contract tests:** every service's responses are validated against its OpenAPI spec in tests; the pipeline fails on drift.

### 8.8 Retries and resilience
Rules, applied in `pkg/platform/resilience` and used by every client:

| Concern | Rule |
|---|---|
| What is retried | Network errors, timeouts, 502/503/504, 429 (honouring `Retry-After`). Never other 4xx. |
| What is safe to retry | `GET` always; `POST` and others only when an `Idempotency-Key` is sent. |
| Backoff | Exponential with full jitter, base 100 ms, cap 2 s, at most 3 attempts. |
| Budget | A per-call deadline bounds all attempts together. A retry never outlives the caller's own deadline. |
| Circuit breaker | Per downstream service; opens after sustained failures, half-open probe, state exported as a metric. |
| Bulkhead | Bounded concurrency per downstream. |
| Timeouts | Connect 1 s, overall default 3 s, always from context. |
| Events | At-least-once delivery. Consumers are idempotent (a `processed_events` table keyed by event id). A failed message is redelivered with backoff, and after N attempts goes to a dead-letter stream with an alert and a replay tool. |
| Outbox | A relay publishes pending rows in order, retrying forever with backoff; rows are marked published only after the broker acknowledges. |

Every retry logs at `warn` with the attempt number and increments a counter, so retry storms are visible.

### 8.9 Security
- **Authentication:** OIDC. The SPA signs in with the authorization code flow and PKCE; the access token is a short-lived JWT held in memory (not local storage). The gateway validates it; services **also** validate it (defence in depth, not trust in the network).
- **Authorization:** roles `finance`, `collections_agent`, `viewer`, `admin`, carried as token claims, plus **row scoping** by `tenant_id` in every query (the demo has one tenant, the model is multi-tenant from day one). Route policies are declared next to routes and tested.
- **Service to service:** the user token is forwarded for user-initiated calls; background jobs use a client-credentials service account with narrow scopes. In the cluster, mTLS comes from the platform (service mesh or CNI) and network policies deny everything not listed.
- **Input and output hardening:** parameterized SQL only (sqlc), strict JSON, size limits, output encoding in templates, `Content-Security-Policy`, `X-Content-Type-Options`, `Referrer-Policy`, HSTS and `frame-ancestors none` on the gateway, an explicit CORS allow-list.
- **Secrets:** environment or mounted secrets only; nothing in the repo; `gitleaks` in CI.
- **Supply chain:** pinned dependencies, `govulncheck`, `gosec`, `npm audit`, Trivy scan of images, SBOM per image, signed images.
- **Audit:** disputes and resolutions record who, what, when, and from which request id, in an append-only table.
- **Privacy:** customer email and name are masked in logs and traces.

### 8.10 Configuration and feature flags
Typed config per service, validated at startup (fail fast with a clear message). A tiny flag provider (environment-backed, behind an interface) lets the demo change ship dark if wanted. The flag set name travels in baggage so traces show which behaviour ran.

### 8.11 Time
All time goes through `clock.Clock`. Production uses the system clock; tests and the demo environment can use a settable clock, which is how the integration test advances "today" past a due date without waiting.

## 9. Data model highlights

Each table has `id`, `tenant_id`, `created_at`, `updated_at`, `version` (for optimistic locking). Selected tables:

- invoice-service: `customers`, `invoices`, `invoice_lines`, `payments`, `credits`, `processed_events`, `outbox`, `idempotency_keys`
- dispute-service: `disputes` (unique open dispute per invoice), `dispute_notes`, `dispute_audit`, `outbox`
- collections-service: `reminder_plans`, `reminders` (index on `status, due_at` for the runner), `processed_events`, `outbox`
- notification-service: `deliveries`, `processed_commands`

Indexes and constraints are part of the migrations, with a comment on each explaining why.

## 10. Web UI

Screens (all responsive, keyboard accessible, WCAG AA contrast):

1. **Sign in** (redirect to the identity provider).
2. **Invoices list**: filters (status, overdue, customer), search, pagination; a status badge per row.
3. **Invoice detail**: header and totals, line items, payments, **dispute panel**, and the **reminder timeline**. This is the screen the demo change updates ("Reminders paused: disputed" with the reason and the dispute link).
4. **Customer page**: invoices for the customer, with overdue totals (Atlas Supply is the demo account).
5. **Disputes**: list, detail, notes, resolve action (role `finance`).
6. **Collections**: upcoming and recent reminders, with a run-now button for admins.

Structure: feature folders; server state in TanStack Query; forms with `react-hook-form` and `zod` schemas that mirror the API; a generated, typed API client; an error boundary plus one toast and inline-error convention that renders the problem document (shows `detail` and the `request_id`); loading and empty states everywhere; `data-testid` on key elements for Playwright. The web telemetry module starts a span per user action and sends `traceparent` with each request.

## 11. Observability pack

Shipped in `deploy/compose` and dashboards in the repo:
- Grafana dashboard per service (RED, pool, broker lag) and one **Business** dashboard (reminders sent, suppressed by reason, open disputes, outbox backlog).
- Alerts as code: error rate, p95 latency, dead-letter depth, outbox lag, breaker open.
- A prepared trace link for the demo: UI click, gateway, collections, invoice, disputes, broker, notification, in one trace.

## 12. Testing strategy

| Level | What | Tooling |
|---|---|---|
| Unit | Domain rules, policies, mappers, error mapping | `go test`, table-driven, race detector on |
| Component | One service with a real Postgres and in-memory broker fake | `testcontainers-go` |
| Contract | Responses validated against OpenAPI; events against JSON Schema | generated validators |
| Integration | Cross-service scenarios in compose, with the settable clock | `tests/integration` |
| UI | Components with MSW; full flows in a browser | Vitest, Playwright |
| Non-functional | Basic load smoke, resilience (kill the broker, slow the dispute service) | k6 plus scripted fault injection |

The scenario from step 7 is written as a test from day one, and **fails** on the baseline: two overdue invoices, one disputed, assert that only the undisputed one gets a reminder; then resolve the dispute and assert reminders resume only if a balance remains. The demo change turns it green.

## 13. Build, release and environments

- Environments: `local` (compose), `staging`, `production` (Kustomize overlays).
- CI on every pull request: lint, vet, unit and component tests, vulnerability and secret scans, image builds, contract checks, integration suite, web tests. A separate `deploy` workflow promotes images by digest and takes an environment and a version, so a release can be scheduled for a window.
- Images are built once and promoted, never rebuilt per environment.
- Database migrations run as a gated job before the new version rolls out, and are written to be backward compatible (expand, then contract).
- Rollout: rolling update with readiness gates; rollback by redeploying the previous digest.

## 14. Review policy and risk tiers (for demo step 5)

Risk is declared in the repo so a review decision can be explained:

| Path | Tier | Policy |
|---|---|---|
| `services/collections/internal/domain/**` and `app/**` | Medium | One reviewer from the Collections owners |
| `services/*/migrations/**` | High | Reviewer plus a database owner |
| `pkg/platform/authx/**`, `deploy/**` | High | Security owner required |
| `web/**` | Low | One reviewer |
| Tests and docs only | Low | Auto-approve eligible |

`CODEOWNERS` expresses the owners; a small `docs/review-policy.md` states the tiers in plain words.

## 15. Delivery plan

| Phase | Content | Output |
|---|---|---|
| 0 | Repo, Makefile, `pkg/platform` skeleton (config, logx, otelx, errx, httpx, clock), compose with Postgres, NATS, Collector, Grafana stack | Empty service boots with logs, traces and health |
| 1 | `invoice-service` and `dispute-service`, OpenAPI, migrations, events, seed data | Create and read invoices; open and resolve disputes |
| 2 | `collections-service` and `notification-service` with the policy chain (no dispute policy), outbox, runner, Mailpit | Baseline behaviour: both invoices get reminders |
| 3 | Gateway, Dex, auth, rate limits, aggregate endpoint | Secured edge |
| 4 | React app, generated client, all screens, telemetry | Full UI |
| 5 | Integration suite (step 7 test failing on baseline), Playwright flows, dashboards, alerts | Demo-ready baseline |
| 6 | CI workflows, images, Kustomize overlays, docs and runbooks, demo script and reset command | Pipeline and environments |
| 7 | Rehearsal: run the demo change by hand once, confirm the diff is small and the story holds | Sign-off |

`make demo-reset` returns the data to the "before" state (two overdue invoices, one disputed) in seconds, so the demo can be repeated.

## 16. Decisions taken (2026-12-20)

1. **Repository:** new standalone repo at `~/Documents/projects/invoiceflow` (local git first; GitHub and Jira project `INV` connect later).
2. **Sign-in:** SPA with authorization code flow and PKCE, token in memory.
3. **Broker:** NATS JetStream, behind an interface so it can be swapped.
4. **Go tooling:** Go is not installed on this machine. Build, test and lint run inside `golang` containers through the Makefile; nothing to install.
5. **Deploy target:** Docker Compose plus Kustomize manifests. A local `kind` cluster was not asked about and is left out; it can be added in phase 6 if wanted.
