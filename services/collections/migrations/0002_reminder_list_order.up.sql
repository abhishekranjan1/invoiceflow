-- Expand-only: serves GET /v1/reminders (latest due first, keyset on due_at and id).
-- Why: the list reads one tenant's reminders in this exact order, so the index replaces a sort.
CREATE INDEX reminders_list_idx ON reminders (tenant_id, due_at DESC, id DESC);
