# ADR 0005: hand-written OpenAPI with contract tests, no code generation

Status: accepted (design draft 1, 2026-12-20)

## Context
HTTP contracts between the gateway, services and the UI must be explicit and checked. Generated servers and clients hide the code an agent or reviewer is supposed to read.

## Decision
Keep the OpenAPI documents in `api/openapi/`, written by hand. Contract tests (`pkg/platform/contracttest`) check real responses against them. The UI types are derived from the documents with a small script (`gen:api`), not a generator-owned server.

## Consequences
- The contract is reviewable prose and a test, not generated output.
- Drift is caught by a failing test, not by discipline.
- More typing by hand than a generator would need.
