-- Expand-only: serves GET /v1/disputes (newest first, keyset on created_at and id).
-- Why: the list reads one tenant's disputes in this exact order, so the index replaces a sort.
CREATE INDEX disputes_by_created ON disputes (tenant_id, created_at DESC, id DESC);
