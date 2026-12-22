# ADR 0004: trusted principal headers behind the gateway

Status: accepted (design draft 1, 2026-12-20)

## Context
Services need to know who is calling (user, tenant, roles). Defence in depth says each service should not blindly trust the network, but the demo also needs the services to be callable directly, with curl, and by collections as a background caller.

## Decision
The gateway validates the OIDC token, maps it to a principal and sends it to upstreams as `X-Principal-User`, `X-Principal-Tenant` and `X-Principal-Roles`. Services read those headers only when `TRUST_PRINCIPAL_HEADERS=true`; the gateway refuses to start if that is true on itself, and ignores any such header from the caller. In the cluster, NetworkPolicies allow only the gateway (and collections for its one call to invoice) to reach a service, so the headers cannot be forged from elsewhere.

## Consequences
- Anyone who can reach a service port can claim any identity: the NetworkPolicy is part of the security model, and `make k8s-check` guards its edges.
- Local demos can call a service with plain curl and chosen headers.
- Verifying the token again in each service (DESIGN.md section 8.9) or mTLS from a mesh is the next hardening step, not done here.
