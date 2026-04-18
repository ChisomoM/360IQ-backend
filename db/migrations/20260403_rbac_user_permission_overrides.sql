-- RBAC Redesign: Create user_permission_overrides table
-- This migration is idempotent

CREATE TABLE IF NOT EXISTS user_permission_overrides (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    user_id UUID NOT NULL,
    permission_id UUID NOT NULL,
    granted BOOLEAN NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Create unique index to prevent duplicate overrides
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_overrides_tenant_user_permission') THEN
        CREATE UNIQUE INDEX idx_overrides_tenant_user_permission 
            ON user_permission_overrides(tenant_id, user_id, permission_id) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Create index on tenant_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_permission_overrides_tenant_id') THEN
        CREATE INDEX idx_user_permission_overrides_tenant_id ON user_permission_overrides(tenant_id);
    END IF;
END $$;

-- Create index on user_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_permission_overrides_user_id') THEN
        CREATE INDEX idx_user_permission_overrides_user_id ON user_permission_overrides(user_id);
    END IF;
END $$;

-- Add foreign key constraints
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_user_permission_overrides_user') THEN
        ALTER TABLE user_permission_overrides 
            ADD CONSTRAINT fk_user_permission_overrides_user 
            FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_user_permission_overrides_permission') THEN
        ALTER TABLE user_permission_overrides 
            ADD CONSTRAINT fk_user_permission_overrides_permission 
            FOREIGN KEY (permission_id) REFERENCES permissions(id) ON DELETE CASCADE;
    END IF;
END $$;
