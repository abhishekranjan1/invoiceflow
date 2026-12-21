DROP TABLE IF EXISTS idempotency_keys;
DROP TRIGGER IF EXISTS dispute_audit_no_change ON dispute_audit;
DROP TABLE IF EXISTS dispute_audit;
DROP FUNCTION IF EXISTS dispute_audit_append_only();
DROP TABLE IF EXISTS dispute_notes;
DROP TABLE IF EXISTS disputes;
