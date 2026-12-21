# Error codes

Every failure leaves a service as one RFC 9457 `application/problem+json` document with a stable
`code`. The code, not the message, is what clients and tests rely on. Statuses come from the
error kind (`pkg/platform/errx/status.go`) unless the table says otherwise.

| Kind | HTTP status |
|---|---|
| not_found | 404 |
| invalid | 422 |
| conflict | 409 |
| unauthenticated | 401 |
| forbidden | 403 |
| unavailable | 503 (retryable) |
| internal | 500 |

## Codes

| Code | Status | Meaning |
|---|---|---|
| `internal.error` | 500 | Unexpected failure; the body never names the cause. |
| `request.invalid_json` | 400 | The body is not valid JSON. |
| `request.unknown_field` | 400 | The body has a field the contract does not define. |
| `request.trailing_data` | 400 | Data follows the first JSON value. |
| `request.unsupported_media_type` | 415 | `Content-Type` is not `application/json`. |
| `request.too_large` | 413 | The body is over the size limit. |
| `request.invalid_cursor` | 422 | The pagination cursor cannot be decoded. |
| `request.invalid_limit` | 422 | The page size is out of range. |
| `idempotency.key_reuse` | 422 | The `Idempotency-Key` was used before with a different body. |
| `idempotency.in_progress` | 409 | The first request with this key is still running. |
| `dependency.circuit_open` | 503 | The circuit breaker for a downstream service is open (retryable). |
| `dependency.too_busy` | 503 | The bulkhead for a downstream service is full (retryable). |
| `invoice.not_found` | 404 | No invoice with that id for the tenant. |
| `invoice.invalid_transition` | 409 | The status change is not allowed from the current status. |
| `invoice.invalid_amount` | 422 | The amount is not whole minor units, or is negative. |
| `dispute.already_open` | 409 | The invoice already has an active dispute. |
| `event.invalid_payload` | 422 | An event payload failed validation; the detail names the field. |

Unauthenticated (401) and forbidden (403) responses use the codes `auth.unauthenticated` and
`auth.forbidden` unless a service documents a more specific one here.

Add a row here in the same change that adds a code.
