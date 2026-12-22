# Runbook: the eight-step demo

The story is in [DESIGN.md section 2](../DESIGN.md). This page is the script: what to say, what to run, what is on screen.
Run everything from the repository root with the stack up (`cp deploy/compose/env.example deploy/compose/.env`, `make up`, `make seed`).

Before every run: `make demo-reset` returns the data to the baseline (Atlas Supply, `INV-1041` and `INV-1042` overdue, a dispute open on `INV-1042`).

| # | Step | Run / open | Screen (`web/docs/screens/`) | What the audience sees |
|---|---|---|---|---|
| 1 | Rough Jira ticket (`INV`): "pause reminders for disputed invoices" | open `README.md`, `docs/DESIGN.md`, `docs/adr/` | none | a plain repo a planner can read |
| 2 | Feature plan | `docs/DESIGN.md` section 3 (service boundaries) | `04-disputes-360.png` (the dispute) | the plan names Collections, Disputes, Invoice |
| 3 | Tech design, cost, ETA | `services/collections/internal/policy/` and `buildChain` (below); `make demo-reset` | `03-invoice-detail.png` (reminder timeline) | one seam; queued reminders are covered because policies run at send time |
| 4 | Pull request | `make test-feature` **fails on purpose**, then the change, then `make test`, `make web-test` | `03-invoice-detail.png` ("Paused: disputed" appears after the change) | `FAIL: disputed invoice INV-1042 was reminded` turns green |
| 5 | Review decision | `CODEOWNERS`, DESIGN.md section 14 risk tiers | none | `services/collections/internal/**` is Medium, one Collections reviewer |
| 6 | Build | GitHub Actions, workflow `ci` (Run workflow, or the PR run) | none | format, vet, tests, gosec, gitleaks, web, k8s-check, images, Trivy, SBOM |
| 7 | Verify across services | `make demo-reset`, `make test-baseline`, `make test-feature`, `make demo-check`, then Grafana trace | `02-invoices.png`, `03-invoice-detail.png` | one trace: UI click, gateway, collections, invoice, broker, notification; mail catcher holds one reminder, not two |
| 8 | Schedule deployment | Actions, workflow `deploy`: `environment=staging`, `version=<sha>`, `not_before=<time>` | none | approval gate, window, promote by digest; see [deploy.md](deploy.md) |

## The commands

| Command | What it does | Expected |
|---|---|---|
| `make demo-reset` | empties every service table, reseeds the baseline, prints counts | two overdue invoices, one open dispute |
| `make test-baseline` | scenarios documenting today's behaviour | passes |
| `make test-feature` | the finished behaviour (`-tags 'integration feature_dispute_pause'`) | **fails before the change** with `disputed invoice INV-1042 was reminded`; passes after |
| `make demo-check` | runs `scripts/demo-check-*.sh` in name order, stops at the first failure | see below |

The demo-check scripts (`auth` also exists; the three epic checks are):

| Script | Proves |
|---|---|
| `scripts/demo-check-e1.sh` | overdue list for Atlas Supply, an unknown JSON field is refused, prints the trace id to look up in Grafana |
| `scripts/demo-check-e2.sh` | resolving the dispute on `INV-1042` puts both events on the `DISPUTE` stream |
| `scripts/demo-check-e3.sh` | after reset, a reminder run mails **two** reminders (including the disputed invoice) and `make test-feature` fails for the stated reason |

`demo-check-e3.sh` asserts today's baseline, including that `make test-feature` fails. Once the demo change lands it will
(correctly) fail at that assertion; update it to expect one mail and a passing feature test as part of the same change.

## Where the DisputePolicy goes

One new policy file next to the others in `services/collections/internal/policy/`, then one line in `buildChain` in
`services/collections/cmd/collections/main.go`, the only place the chain is assembled:

```go
func buildChain(clk policy.Clock, invoices policy.InvoiceLookup, hours policy.BusinessHours) *policy.Chain {
	return policy.NewChain(
		policy.NewInvoiceStillOwedPolicy(invoices),
		policy.NewBusinessHoursPolicy(clk, hours),
		// DisputePolicy goes here: suppress with reason "invoice_disputed" while a dispute is open.
	)
}
```

It needs a dispute lookup client in `services/collections/internal/adapters/clients/` (the baseline has none; that is why the
cluster NetworkPolicy has no collections to dispute edge). **When the feature lands, add that edge in the same change**:
an egress rule on collections and an ingress rule on dispute in `deploy/k8s/base/networkpolicy.yaml`, and replace the
"no collections to dispute edge" check in `scripts/deploy/check_manifests.py` with a check for exactly that one edge.
A lookup that fails must defer the reminder, never send it (DESIGN.md section 7.3).

## Reset and tidy

`make demo-reset` between runs. `make down` stops the stack and deletes its data.
