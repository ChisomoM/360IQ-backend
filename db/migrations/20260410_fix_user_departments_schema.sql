-- Fix user_departments table: Add missing columns for GORM BaseModel and multi-tenancy
-- This migration ensures the table matches the UserDepartment model structure:
-- - id (UUID PK from BaseModel)
-- - tenant_id (for multi-tenant isolation)
-- - user_id, department_id (relationship fields)
-- - created_at, updated_at, deleted_at (BaseModel audit fields)

-- Step 1: Add tenant_id if it doesn't exist (multi-tenancy column)
-- This is critical for the handler: models.UserDepartment{TenantID: tenantID, ...}
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'tenant_id') THEN
        ALTER TABLE user_departments ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
    END IF;
END $$;

-- Step 2: Add id column with UUID generation if doesn't exist
-- GORM BaseModel requires this as the primary key
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'id') THEN
        ALTER TABLE user_departments ADD COLUMN id UUID DEFAULT gen_random_uuid();
        UPDATE user_departments SET id = gen_random_uuid() WHERE id IS NULL;
        ALTER TABLE user_departments ALTER COLUMN id SET NOT NULL;
    END IF;
END $$;

-- Step 3: Set primary key to id if not already set
DO $$
BEGIN
    -- Drop the old composite primary key if it exists
    IF EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE table_name = 'user_departments' AND constraint_type = 'PRIMARY KEY' AND constraint_name NOT LIKE '%_id_pkey') THEN
        ALTER TABLE user_departments DROP CONSTRAINT user_departments_pkey;
        -- Add new primary key on id
        ALTER TABLE user_departments ADD CONSTRAINT user_departments_pkey PRIMARY KEY (id);
    ELSIF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE table_name = 'user_departments' AND constraint_type = 'PRIMARY KEY') THEN
        -- If no primary key exists at all, add one on id
        ALTER TABLE user_departments ADD CONSTRAINT user_departments_pkey PRIMARY KEY (id);
    END IF;
END $$;

-- Step 4: Add BaseModel audit columns if they don't exist
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'created_at') THEN
        ALTER TABLE user_departments ADD COLUMN created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'updated_at') THEN
        ALTER TABLE user_departments ADD COLUMN updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'deleted_at') THEN
        ALTER TABLE user_departments ADD COLUMN deleted_at TIMESTAMP WITH TIME ZONE;
    END IF;
END $$;

-- Step 5: Ensure all indexes exist for optimal query performance
-- Delete-at index for soft deletes
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_deleted_at') THEN
        CREATE INDEX idx_user_departments_deleted_at ON user_departments(deleted_at);
    END IF;
END $$;

-- Tenant ID index for multi-tenant filtering
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_tenant_id') THEN
        CREATE INDEX idx_user_departments_tenant_id ON user_departments(tenant_id);
    END IF;
END $$;

-- User ID index for department lookups
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_user_id') THEN
        CREATE INDEX idx_user_departments_user_id ON user_departments(user_id);
    END IF;
END $$;

-- Unique constraint: prevent duplicate assignments (with soft delete awareness)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_tenant_user_dept') THEN
        CREATE UNIQUE INDEX idx_user_departments_tenant_user_dept
            ON user_departments(tenant_id, user_id, department_id)
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 6: Verify foreign key constraints exist and are correct
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_user_departments_user') THEN
        ALTER TABLE user_departments 
            ADD CONSTRAINT fk_user_departments_user 
            FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_user_departments_department') THEN
        ALTER TABLE user_departments 
            ADD CONSTRAINT fk_user_departments_department 
            FOREIGN KEY (department_id) REFERENCES departments(id) ON DELETE CASCADE;
    END IF;
END $$;