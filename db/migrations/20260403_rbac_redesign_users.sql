-- RBAC Redesign: Add role_slug column to users table
-- This migration is idempotent

-- Add role_slug column if not exists
DO $$ 
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns 
                   WHERE table_name='users' AND column_name='role_slug') THEN
        ALTER TABLE users ADD COLUMN role_slug TEXT DEFAULT 'user' NOT NULL;
    END IF;
END $$;

-- Create index on tenant_id + role_slug if not exists
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_users_role_slug') THEN
        CREATE INDEX idx_users_role_slug ON users(tenant_id, role_slug);
    END IF;
END $$;

-- Add foreign key constraint for role_slug (idempotent, multi-tenant scoped)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_users_role_slug') THEN
        ALTER TABLE users 
            ADD CONSTRAINT fk_users_role_slug 
            FOREIGN KEY (tenant_id, role_slug) REFERENCES roles(tenant_id, slug) ON DELETE RESTRICT;
    END IF;
END $$;
