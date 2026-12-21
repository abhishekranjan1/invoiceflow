-- Invoice service schema. Every row carries tenant_id (all queries are tenant scoped),
-- created_at, and a version column for optimistic locking.

CREATE TABLE customers (
    id          text        PRIMARY KEY,
    tenant_id   text        NOT NULL,
    name        text        NOT NULL,
    email       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     integer     NOT NULL DEFAULT 1
);

-- Keyset paging of customers is on (created_at, id) within a tenant.
CREATE INDEX customers_tenant_created_idx ON customers (tenant_id, created_at, id);

CREATE TABLE invoices (
    id          text        PRIMARY KEY,
    tenant_id   text        NOT NULL,
    customer_id text        NOT NULL REFERENCES customers (id),
    number      text        NOT NULL,
    status      text        NOT NULL CHECK (status IN ('draft', 'open', 'partially_paid', 'paid', 'void')),
    issue_date  date        NOT NULL,
    due_date    date        NOT NULL,
    currency    char(3)     NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     integer     NOT NULL DEFAULT 1,
    -- A number is unique per tenant so the same invoice cannot be created twice.
    UNIQUE (tenant_id, number)
);

-- Serves the invoice list filters (customer, status, overdue by due date).
CREATE INDEX invoices_list_idx ON invoices (tenant_id, customer_id, status, due_date);
-- Keyset paging order.
CREATE INDEX invoices_tenant_created_idx ON invoices (tenant_id, created_at, id);

CREATE TABLE invoice_lines (
    id           text        PRIMARY KEY,
    tenant_id    text        NOT NULL,
    invoice_id   text        NOT NULL REFERENCES invoices (id),
    position     integer     NOT NULL,
    description  text        NOT NULL,
    quantity     integer     NOT NULL CHECK (quantity > 0),
    amount_minor bigint      NOT NULL CHECK (amount_minor >= 0), -- unit price in minor units
    created_at   timestamptz NOT NULL DEFAULT now(),
    version      integer     NOT NULL DEFAULT 1,
    UNIQUE (invoice_id, position)
);

CREATE TABLE payments (
    id           text        PRIMARY KEY,
    tenant_id    text        NOT NULL,
    invoice_id   text        NOT NULL REFERENCES invoices (id),
    amount_minor bigint      NOT NULL CHECK (amount_minor >= 0),
    paid_at      timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    version      integer     NOT NULL DEFAULT 1
);

CREATE INDEX payments_invoice_idx ON payments (tenant_id, invoice_id);

-- Stored response per Idempotency-Key; a repeat inside the window returns it unchanged.
CREATE TABLE idempotency_keys (
    tenant_id     text        NOT NULL,
    key           text        NOT NULL,
    request_hash  text        NOT NULL,
    status        integer     NOT NULL DEFAULT 0,
    content_type  text        NOT NULL DEFAULT '',
    body          bytea       NOT NULL DEFAULT ''::bytea,
    created_at    timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, key)
);

-- Expired keys are purged by age (the store treats rows older than its ttl as absent).
CREATE INDEX idempotency_keys_by_age ON idempotency_keys (created_at);
