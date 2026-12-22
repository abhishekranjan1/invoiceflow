# InvoiceFlow

InvoiceFlow is a sample invoice management app for SFOS demos: Go microservices
(invoices, disputes, collections, notifications), a NATS message broker, a Postgres
database per service, and a React web UI. It is built to be easy to read and easy to
change, with real tests and a real CI pipeline behind every demo step.

## Documents

- [docs/DESIGN.md](docs/DESIGN.md): what the app is and how it is built.
- [docs/BUILD-BRIEF.md](docs/BUILD-BRIEF.md): rules for contributors and helper agents.

## Commands

Go runs from the machine when installed, otherwise in a container through
`scripts/go-container.sh`. Add `CONTAINER=1` to force the container.

| Target | What it does |
|---|---|
| `make up` / `make down` | Start or stop the Compose stack (every `deploy/compose/docker-compose*.yml`) |
| `make seed` | Load the demo data |
| `make test` | Unit tests |
| `make lint` | `go vet` and a gofmt check |
| `make test-integration` | Integration tests (need the stack) |
| `make test-feature` | Tests behind the dispute-pause feature tag |
| `make demo-reset` | Return the stack to the baseline demo state |
| `make demo-check` | Run every `scripts/demo-check-*.sh` in order, stop at first failure |
| `make events-tail` | Print every event on the broker |
| `make docker-test` | `make test` inside the Go container |

Settings come from environment variables; see `.env.example`.

## Run the demo

```
cp deploy/compose/env.example deploy/compose/.env   # once; test values only
make up                                              # Postgres, NATS, five services, Mailpit, Grafana stack
make seed                                            # Atlas Supply, INV-1041 and INV-1042 overdue, INV-1042 disputed
make demo-check                                      # runs the three scripted demo checks
```

| What | Where |
|---|---|
| Invoice, dispute, collections, notification APIs | http://127.0.0.1:8081, 8082, 8083, 8084 (principal headers `X-Principal-User`, `X-Principal-Tenant`, `X-Principal-Roles`) |
| Web app (sign in with a test user below) | http://localhost:3030 |
| Gateway API (needs a token) | http://localhost:8080/api/v1/... |
| Sign-in provider (Dex) | http://localhost:5556/dex |
| Mail catcher (the reminders land here) | http://127.0.0.1:8025 |
| Grafana (traces, metrics, logs) | http://127.0.0.1:3000 |
| NATS monitoring | http://127.0.0.1:58222 |

`make demo-reset` puts the data back to the starting point (two overdue invoices, one disputed).
`make down` stops everything.

## Test users

Local test users for the web app, defined in `deploy/compose/dex/config.yaml`. They are test-only
values for the local stack; never reuse them anywhere real.

| User | Password | Role | Can do |
|---|---|---|---|
| `alex@invoiceflow.test` | `alex-local-test` | admin | everything, including "Run reminders now" |
| `fiona@invoiceflow.test` | `fiona-local-test` | finance | record payments; open, review and resolve disputes |
| `carl@invoiceflow.test` | `carl-local-test` | collections_agent | read only for now |
| `vera@invoiceflow.test` | `vera-local-test` | viewer | read only |

Open http://localhost:3030, click Sign in, and use one of the pairs above. The token is kept in
memory only, so reloading the page signs you out. The demo data is Atlas Supply with INV-1041
(overdue), INV-1042 (overdue, disputed) and INV-1039 (paid); `make demo-reset` restores it.

## The baseline has one deliberate gap

Collections reminds the customer about **both** overdue invoices, including the disputed one
(INV-1042). The scenario that describes the finished behaviour fails on purpose:

```
make test-baseline   # passes: documents today's behaviour
make test-feature    # fails: "disputed invoice INV-1042 was reminded"
```

The fix is one new policy in `services/collections/internal/policy`, added in one place
(`buildChain` in `services/collections/cmd/collections/main.go`); see
`services/collections/README.md`.

## Tests

`make test` runs the unit tests (no Docker). `make test-integration` runs the tests that need
Postgres and NATS against the running stack, each package in its own scratch database.

## Deploying

Images are built once by CI and promoted by digest; the manifests are Kustomize (`deploy/k8s`: `base`,
`overlays/staging`, `overlays/production`). No cluster is needed to check them: `make k8s-check` runs
`kustomize build`, `kubeconform -strict` and the policy checks in `scripts/deploy/check-manifests.sh`.

- [docs/runbooks/deploy.md](docs/runbooks/deploy.md): set up an environment, promote, schedule a window, verify, roll back.
- [docs/runbooks/migrations.md](docs/runbooks/migrations.md): the gated migration Jobs and the expand/contract rule.
- [docs/runbooks/incident-basics.md](docs/runbooks/incident-basics.md): find a request by id in Loki and its trace in Tempo.
- [docs/runbooks/demo.md](docs/runbooks/demo.md): the eight-step demo, mapped to make targets and screens.
- [docs/adr/](docs/adr/README.md): the architecture decisions taken so far.
- Secrets are inputs, never in the repository; see `deploy/k8s/examples/secrets.example.yaml` (test-only, not applied).
