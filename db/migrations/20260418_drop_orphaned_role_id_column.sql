-- Drop orphaned role_id column from users table
-- The User model transitioned to role_slug-based RBAC in the redesign.
-- The role_id column was never used by the Go model and has been superseded
-- by the slug-based approach with explicit foreign key (TenantID, RoleSlug).
-- This migration removes the obsolete column and its constraints.

DO $$
BEGIN
    -- Drop the foreign key constraint if it exists
    IF EXISTS (
        SELECT 1 FROM pg_constraint 
        WHERE conname = 'fk_users_role_id' AND conrelid = 'users'::regclass
    ) THEN
        ALTER TABLE users DROP CONSTRAINT fk_users_role_id;
    END IF;

    -- Drop the index on role_id if it exists
    IF EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_users_tenant_role_id') THEN
        DROP INDEX CONCURRENTLY idx_users_tenant_role_id;
    END IF;

    -- Drop the role_id column if it exists
    IF EXISTS (
        SELECT 1 FROM information_schema.columns 
        WHERE table_name = 'users' AND column_name = 'role_id'
    ) THEN
        ALTER TABLE users DROP COLUMN role_id;
    END IF;

EXCEPTION WHEN OTHERS THEN
    -- Log but don't fail if constraints/columns don't exist
    RAISE NOTICE 'Migration cleanup: %', SQLERRM;
END $$;
