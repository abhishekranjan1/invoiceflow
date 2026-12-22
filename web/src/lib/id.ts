/** A fresh idempotency key; one per mutation attempt. */
export function newIdempotencyKey(): string {
  return crypto.randomUUID();
}
