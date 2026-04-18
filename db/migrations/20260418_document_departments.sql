-- 20260418_document_departments.sql
-- Creates the document_departments join table for many-to-many document↔department relationships.
-- is_primary marks the canonical owning department (used for analytics attribution).
-- All rows (primary or not) define the visibility scope for access gates.
--
-- Migration plan:
--   1. Create the table.
--   2. Backfill from documents.department_id (all existing rows become is_primary = true).
--   3. documents.department_id is kept for this phase and will be dropped in a follow-up.

-- ─── Create join table ────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS document_departments (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id   UUID        NOT NULL,
    department_id UUID        NOT NULL,
    tenant_id     TEXT        NOT NULL,
    is_primary    BOOLEAN     NOT NULL DEFAULT false,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at    TIMESTAMPTZ,
    UNIQUE (document_id, department_id)
);

-- ─── Indexes ──────────────────────────────────────────────────────────────────
CREATE INDEX IF NOT EXISTS idx_doc_depts_document_id   ON document_departments (document_id)   WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_doc_depts_department_id ON document_departments (department_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_doc_depts_tenant_id     ON document_departments (tenant_id)     WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_doc_depts_primary       ON document_departments (document_id, is_primary) WHERE deleted_at IS NULL;

-- ─── Backfill from documents.department_id ────────────────────────────────────
-- Every existing non-null department_id becomes a primary row in the join table.
INSERT INTO document_departments (id, document_id, department_id, tenant_id, is_primary, created_at, updated_at)
SELECT
    gen_random_uuid(),
    d.id,
    d.department_id,
    d.tenant_id,
    true,
    d.created_at,
    NOW()
FROM documents d
WHERE d.department_id IS NOT NULL
  AND d.deleted_at IS NULL
ON CONFLICT (document_id, department_id) DO NOTHING;
