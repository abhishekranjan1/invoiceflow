# ADR 0003: hexagonal layout inside every service

Status: accepted (design draft 1, 2026-12-20)

## Context
The demo asks an agent to change behaviour in one place and review a small diff. A tangle of handlers, SQL and business rules makes that impossible.

## Decision
Each service has `internal/domain` (rules, no I/O), `internal/app` (use cases), ports as interfaces, and `internal/adapters` (HTTP, Postgres, NATS, clients). `cmd/<service>` wires them. In Collections the reminder policy chain is the seam, assembled in one function, `buildChain`.

## Consequences
- A new rule is a new policy plus one line in `buildChain`; reviewers can map paths to risk tiers (DESIGN.md section 14).
- Domain and app tests run without Docker.
- More files and interfaces than a flat service; accepted for readability and testability.
