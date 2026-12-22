# Runbook: database migrations

Each service owns its database and ships its migrations inside its image. The image's `migrate` subcommand applies them
and exits. In Kubernetes that is one Job per service (`<service>-migrate`, in `deploy/k8s/base`), using only the service's
`<SERVICE>_DATABASE_URL` secret.

## The gate

The deploy workflow applies the Jobs first (everything labelled `invoiceflow.io/stage=pre-migrate`: namespace, service
accounts, Jobs), then runs `kubectl wait --for=condition=complete` on them. If any Job fails or times out (5 minutes), the
workflow stops, prints the Job logs, and **nothing else is applied**: the running version is untouched. Old Jobs are deleted
before the new ones are applied because a Job's pod template cannot be changed.

## The rule: expand, then contract

Old pods keep serving while the Jobs run and while the rollout proceeds, and a rollback runs the old image on the new schema.
So every migration must work with both the previous and the new version of the code.

| Release | Allowed |
|---|---|
| N (expand) | add a table, add a nullable column or one with a default, add an index (`CONCURRENTLY` on big tables), add a new enum value |
| N (code) | write to both old and new shape; read the new shape with a fallback |
| N+1 (contract) | drop the old column or table, add `NOT NULL`, rename (as add + copy + drop), only after N has been live everywhere and no rollback to before N is wanted |

Never in one release: drop or rename something the running version reads; add a `NOT NULL` column without a default;
take a long lock on a hot table; rely on the new code being deployed "at the same moment".

Migrations are High risk in the review policy (`services/*/migrations/**`): a reviewer plus a database owner.

## When a migration Job fails

1. `kubectl -n <namespace> logs job/<service>-migrate`.
2. Fix forward with a new migration or a corrected one in a new release; do not edit a migration that already ran anywhere.
3. Re-run `deploy` with the fixed version. Nothing was rolled out, so there is nothing to undo.

## Locally

`docker compose` runs the same subcommand as `<service>-migrate` before each service starts (`deploy/compose`).
