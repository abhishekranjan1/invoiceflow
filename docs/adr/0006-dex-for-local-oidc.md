# ADR 0006: Dex for local sign-in, an external provider elsewhere

Status: accepted (design draft 1, 2026-12-20)

## Context
The SPA signs in with the authorization code flow and PKCE and the gateway validates the token. The demo must work on a laptop with no cloud account.

## Decision
Local Compose runs Dex with static test users (`deploy/compose/dex`). The gateway only knows an issuer, a JWKS URL and an audience, so staging and production point the same settings at a real external provider through the overlay ConfigMap. Dex is never deployed to a cluster.

## Consequences
- Nothing in the code is Dex-specific; swapping provider is configuration.
- Roles come from token claims, or locally from a principals file that maps email to roles.
- The browser-facing issuer and the in-cluster JWKS URL may differ; both are settings.
