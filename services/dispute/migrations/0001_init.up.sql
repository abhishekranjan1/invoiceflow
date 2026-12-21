-- Dispute service schema. Every table carries tenant_id; every query is scoped by it.
-- The service keeps only the invoice id, never a foreign key into the invoice database.

CREATE TABLE disputes (
    id               TEXT        NOT NULL,
    tenant_id        TEXT        NOT NULL,
    invoice_id       TEXT        NOT NULL,
    reason           TEXT        NOT NULL,
    amount_minor     BIGINT      NOT NULL CHECK (amount_minor > 0),
    currency         TEXT        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    state            TEXT        NOT NULL CHECK (state IN ('open', 'under_review', 'resolved')),
    outcome          TEXT        CHECK (outcome IN ('upheld', 'rejected', 'settled')),
    credit_minor     BIGINT      CHECK (credit_minor > 0 AND credit_minor <= amount_minor),
    opened_by        TEXT        NOT NULL,
    resolved_by      TEXT,
    resolved_at      TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL,
    updated_at       TIMESTAMPTZ NOT NULL,
    version          INTEGER     NOT NULL DEFAULT 1,
    PRIMARY KEY (tenant_id, id),
    -- a resolved dispute has an outcome, an open one never does
    CHECK ((state = 'resolved') = (outcome IS NOT NULL)),
    -- only a settled dispute carries a credit, and it must carry one
    CHECK ((outcome = 'settled') = (credit_minor IS NOT NULL))
);

-- Why: at most one active dispute per invoice, enforced by the database even under races.
CREATE UNIQUE INDEX one_active_dispute_per_invoice
    ON disputes (tenant_id, invoice_id)
    WHERE state <> 'resolved';

-- Why: the status lookup finds the latest dispute of an invoice.
CREATE INDEX disputes_by_invoice ON disputes (tenant_id, invoice_id, created_at DESC);

CREATE TABLE dispute_notes (
    id          TEXT        NOT NULL,
    tenant_id   TEXT        NOT NULL,
    dispute_id  TEXT        NOT NULL,
    author      TEXT        NOT NULL,
    text        TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, dispute_id) REFERENCES disputes (tenant_id, id)
);

-- Why: notes are always read as the list of one dispute, oldest first.
CREATE INDEX dispute_notes_by_dispute ON dispute_notes (tenant_id, dispute_id, created_at);

CREATE TABLE dispute_audit (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id   TEXT        NOT NULL,
    dispute_id  TEXT        NOT NULL,
    action      TEXT        NOT NULL,
    actor       TEXT        NOT NULL,
    request_id  TEXT        NOT NULL,
    detail      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX dispute_audit_by_dispute ON dispute_audit (tenant_id, dispute_id, created_at);

-- Why: the audit trail is append-only; no code path may rewrite history.
CREATE FUNCTION dispute_audit_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispute_audit is append-only (% not allowed)', TG_OP;
END;
$$;

CREATE TRIGGER dispute_audit_no_change
    BEFORE UPDATE OR DELETE ON dispute_audit
    FOR EACH ROW EXECUTE FUNCTION dispute_audit_append_only();

-- Same shape as pkg/platform/idempotency; status is the saved HTTP status (0 while running).
CREATE TABLE idempotency_keys (
    tenant_id     TEXT        NOT NULL,
    key           TEXT        NOT NULL,
    request_hash  TEXT        NOT NULL,
    status        INTEGER     NOT NULL DEFAULT 0,
    content_type  TEXT        NOT NULL DEFAULT '',
    body          BYTEA       NOT NULL DEFAULT ''::bytea,
    created_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, key)
);

-- Why: expired keys are purged by age.
CREATE INDEX idempotency_keys_by_age ON idempotency_keys (created_at);
