-- RBAC Redesign: Create user_departments table (many-to-many)
-- This migration is idempotent

CREATE TABLE IF NOT EXISTS user_departments (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    user_id UUID NOT NULL,
    department_id UUID NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Create unique index to prevent duplicate assignments
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_tenant_user_dept') THEN
        CREATE UNIQUE INDEX idx_user_departments_tenant_user_dept 
            ON user_departments(tenant_id, user_id, department_id) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Create index on tenant_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_tenant_id') THEN
        CREATE INDEX idx_user_departments_tenant_id ON user_departments(tenant_id);
    END IF;
END $$;

-- Create index on user_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_user_id') THEN
        CREATE INDEX idx_user_departments_user_id ON user_departments(user_id);
    END IF;
END $$;

-- Add foreign key constraints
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
