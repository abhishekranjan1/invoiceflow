# Browser tests (Playwright)

Run against the live Compose stack (`make up`, then `make seed`). The specs reset and change data,
so they run one at a time and put the demo data back when they finish.

```
E2E_BASE_URL=http://localhost:3030 \
E2E_<ROLE>_EMAIL=... E2E_<ROLE>_PASSWORD=...   # ROLE: VIEWER, FINANCE, ADMIN, COLLECTIONS_AGENT
make web-e2e
```

The users are the Dex test users listed in `deploy/compose/dex/README.md`. Other addresses
(`E2E_INVOICE_URL`, `E2E_COLLECTIONS_URL`, `E2E_MAILPIT_URL`, `E2E_TENANT`, container names for the
service-down tests) default to the local stack and can be overridden.

| Spec | Covers |
|---|---|
| `auth`, `roles` | sign-in and sign-out, nothing token-like in storage, what each of the four roles can see and do |
| `filters` | status, customer, overdue and number filters, empty state, paging past 25 rows, customer search |
| `payments` | partial, invalid, excessive and settling payments |
| `dispute-workflow`, `disputes` | form validation, notes, state filter, upheld / rejected / settled |
| `collections-page`, `collections` | run now, counts that match the mail sent, reminder filter, no duplicate sends |
| `journey` | the demo story from overdue invoices to a resolved dispute |
| `responsive` | every screen at 360, 768 and 1280 px: no sideways overflow, no serious accessibility findings |
| `partial-failure` | stops the dispute or invoice container: partial results, retry, problem with request id |

`journey.spec.ts` on `main` asserts the baseline (both invoices are reminded); the
`rehearsal/dispute-policy` branch asserts the dispute pause.
