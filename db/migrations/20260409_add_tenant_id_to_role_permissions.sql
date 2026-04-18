-- Migration: Add tenant_id to role_permissions table for proper tenant scoping
-- Description: Ensures role_permissions associations are properly tenant-scoped
-- Date: 2026-04-09

-- Add tenant_id column if not exists
DO $$ 
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns 
                   WHERE table_name='role_permissions' AND column_name='tenant_id') THEN
        ALTER TABLE role_permissions ADD COLUMN tenant_id UUID;
    END IF;
END $$;

-- Backfill tenant_id from the roles table
UPDATE role_permissions rp 
SET tenant_id = r.tenant_id::UUID
FROM roles r 
WHERE rp.role_id = r.id AND rp.tenant_id IS NULL;

-- Add NOT NULL constraint after backfill is complete
ALTER TABLE role_permissions ALTER COLUMN tenant_id SET NOT NULL;

-- Add index on tenant_id for query optimization
CREATE INDEX IF NOT EXISTS idx_role_permissions_tenant_id ON role_permissions(tenant_id);

-- Add composite index for efficient filtering by tenant + role
CREATE INDEX IF NOT EXISTS idx_role_permissions_tenant_role ON role_permissions(tenant_id, role_id);

-- Add foreign key constraint to tenants table
ALTER TABLE role_permissions ADD CONSTRAINT fk_role_permissions_tenant_id
FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
