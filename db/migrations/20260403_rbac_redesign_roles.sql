-- RBAC Redesign: Add slug and is_system columns to roles table
-- This migration is idempotent

-- Add slug column if not exists
DO $$ 
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns 
                   WHERE table_name='roles' AND column_name='slug') THEN
        ALTER TABLE roles ADD COLUMN slug TEXT;
    END IF;
END $$;

-- Add is_system column if not exists
DO $$ 
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns 
                   WHERE table_name='roles' AND column_name='is_system') THEN
        ALTER TABLE roles ADD COLUMN is_system BOOLEAN DEFAULT false;
    END IF;
END $$;

-- Create unique index on tenant_id + slug (recreation with nuclear name forces correct columns)
DROP INDEX IF EXISTS idx_roles_tenant_slug;
DROP INDEX IF EXISTS idx_roles_slug;
DROP INDEX IF EXISTS roles_slug_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_roles_multi_tenant_scoped_slug ON roles(tenant_id, slug) WHERE deleted_at IS NULL;

-- Drop old level column if exists (BREAKING CHANGE - backup data first if needed)
-- Commented out for safety - run manually after data migration
-- ALTER TABLE roles DROP COLUMN IF EXISTS level;
