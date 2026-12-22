# ADR 0001: NATS JetStream for events and commands

Status: accepted (design draft 1, 2026-12-20)

## Context
Services must tell each other about state changes (invoice issued, dispute resolved) and hand one consumer a command (send this reminder) without the sender waiting on a slow receiver. The demo needs a broker that is small to run locally and real enough for a client to recognise.

## Decision
Use NATS JetStream. Events go on streams with durable consumers; the send-reminder command goes on a work-queue stream. Queries that need an answer now stay HTTP (DESIGN.md section 3, communication rules).

## Consequences
- One small broker to run in Compose and, in the cluster, as an external input (a URL in a Secret per service).
- Consumers must be idempotent: delivery is at least once (see ADR 0002 and the inbox tables).
- Kafka was not chosen: heavier to run for a demo, and ordering and partitions are not needed here.
- The invoice service consumes `dispute.resolved` (to credit the invoice), so it has a broker setting (`INVOICE_NATS_URL`) and a network path to NATS; its migration job needs neither.
