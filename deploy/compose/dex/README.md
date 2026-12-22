# Local sign-in (Dex)

`config.yaml` runs a throwaway OpenID Connect provider for the local stack. **Everything here
is a local test value**: in-memory storage, no real secrets, never for a shared or production environment.

| User | Email | Password (local test only) | Gateway role |
|---|---|---|---|
| fiona | fiona@invoiceflow.test | `fiona-local-test` | finance |
| carl | carl@invoiceflow.test | `carl-local-test` | collections_agent |
| vera | vera@invoiceflow.test | `vera-local-test` | viewer |
| alex | alex@invoiceflow.test | `alex-local-test` | admin |

- Issuer: `http://localhost:5556/dex` (the name the browser and the tokens use). The gateway
  fetches keys from `http://dex:5556/dex/keys` inside the compose network (`OIDC_JWKS_URL`).
- Client: `invoiceflow-spa`, a public client, authorization code flow with PKCE (S256).
  Redirect URIs: `http://localhost:3030/auth/callback`, `http://localhost:5173/auth/callback`.
- The password grant is off. `scripts/demo-check-auth.sh` signs in through the authorization
  code flow with curl.
- Roles come from `deploy/compose/gateway/principals.yaml` (keyed by email), because Dex static users have no groups.
- The password hashes are bcrypt (cost 10), made once for these test passwords.
