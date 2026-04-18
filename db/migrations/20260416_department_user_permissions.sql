-- Create department_user_permissions table for department-scoped permission assignments
-- This enables per-user, per-department permission overrides (grant or deny specific permissions)
-- Unlike the global UserPermissionOverride table, this table is scoped to a specific department
-- This migration is idempotent

-- Step 1: Create department_user_permissions table
CREATE TABLE IF NOT EXISTS department_user_permissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id TEXT NOT NULL,
    user_id UUID NOT NULL,
    department_id UUID NOT NULL,
    permission_code VARCHAR(255) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Step 2: Create unique index to prevent duplicate permission assignments
-- A user cannot have the same permission twice for the same department
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_dept_user_perms_tenant_user_dept_code') THEN
        CREATE UNIQUE INDEX idx_dept_user_perms_tenant_user_dept_code 
            ON department_user_permissions(tenant_id, user_id, department_id, permission_code) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 3: Create composite index for fast lookups by user and department
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_dept_user_perms_user_dept') THEN
        CREATE INDEX idx_dept_user_perms_user_dept 
            ON department_user_permissions(user_id, department_id) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 4: Create index for fast lookups by department (for listing all permissions in a dept)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_dept_user_perms_dept_id') THEN
        CREATE INDEX idx_dept_user_perms_dept_id 
            ON department_user_permissions(department_id) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 5: Create index on tenant_id for multi-tenant isolation
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_dept_user_perms_tenant_id') THEN
        CREATE INDEX idx_dept_user_perms_tenant_id 
            ON department_user_permissions(tenant_id);
    END IF;
END $$;

-- Step 6: Add foreign key constraints
-- Note: FK constraints are added in add_foreign_keys.sql for consistency with other tables
-- This ensures all FKs are created together after all referenced tables exist
