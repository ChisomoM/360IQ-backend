-- RBAC Redesign: Remove category and is_global_only columns from permissions table
-- This migration is idempotent

-- Drop category column if exists (BREAKING CHANGE - backup data first if needed)
-- Commented out for safety - run manually after data migration
-- ALTER TABLE permissions DROP COLUMN IF EXISTS category;

-- Drop is_global_only column if exists (BREAKING CHANGE - backup data first if needed)
-- Commented out for safety - run manually after data migration
-- ALTER TABLE permissions DROP COLUMN IF EXISTS is_global_only;

-- Ensure unique index on tenant_id + code (recreation with nuclear name forces correct columns)
DROP INDEX IF EXISTS idx_permissions_tenant_code;
DROP INDEX IF EXISTS idx_permissions_code;
DROP INDEX IF EXISTS permissions_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_permissions_multi_tenant_scoped_code ON permissions(tenant_id, code) WHERE deleted_at IS NULL;
