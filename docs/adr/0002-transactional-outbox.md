# ADR 0002: transactional outbox for publishing events

Status: accepted (design draft 1, 2026-12-20)

## Context
A service commits to its database and publishes an event. If either step fails alone, the database and the rest of the system disagree.

## Decision
Write the event to an outbox table in the same transaction as the state change. A relay reads the table and publishes to NATS, marking rows sent. Consumers record processed ids in an inbox table and ignore repeats.

## Consequences
- Commit and event cannot disagree; a broker outage delays events instead of losing them.
- Delivery is at least once and may reorder slightly, so handlers are idempotent.
- Outbox backlog is a first-class metric and alert (observability pack).
- Each service needs the outbox and inbox tables in its own database; migrations ship with the service.
