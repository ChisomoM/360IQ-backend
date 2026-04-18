-- RBAC Redesign: Create maker_checker_rules table
-- This migration is idempotent

CREATE TABLE IF NOT EXISTS maker_checker_rules (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    action_code TEXT NOT NULL,
    resource_type TEXT,
    required_approvals INTEGER NOT NULL DEFAULT 1,
    approver_slug TEXT NOT NULL,
    is_active BOOLEAN DEFAULT true,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Create unique index on tenant_id + action_code + resource_type
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_mc_rules_tenant_action') THEN
        CREATE UNIQUE INDEX idx_mc_rules_tenant_action 
            ON maker_checker_rules(tenant_id, action_code, resource_type) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Create index on tenant_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_rules_tenant_id') THEN
        CREATE INDEX idx_maker_checker_rules_tenant_id ON maker_checker_rules(tenant_id);
    END IF;
END $$;

-- Create index on is_active
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_rules_is_active') THEN
        CREATE INDEX idx_maker_checker_rules_is_active ON maker_checker_rules(is_active);
    END IF;
END $$;

-- Add check constraint for required_approvals (1-5)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_mc_rules_required_approvals') THEN
        ALTER TABLE maker_checker_rules 
            ADD CONSTRAINT chk_mc_rules_required_approvals 
            CHECK (required_approvals >= 1 AND required_approvals <= 5);
    END IF;
END $$;
