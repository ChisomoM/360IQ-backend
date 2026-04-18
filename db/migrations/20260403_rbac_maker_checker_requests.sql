-- RBAC Redesign: Create maker_checker_requests table
-- This migration is idempotent

CREATE TABLE IF NOT EXISTS maker_checker_requests (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    action_code TEXT NOT NULL,
    initiator_user_id UUID NOT NULL,
    resource_id UUID,
    resource_type TEXT,
    status TEXT DEFAULT 'pending' NOT NULL,
    executed_at TIMESTAMP WITH TIME ZONE,
    reason TEXT,
    request_data JSONB,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Create index on tenant_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_requests_tenant_id') THEN
        CREATE INDEX idx_maker_checker_requests_tenant_id ON maker_checker_requests(tenant_id);
    END IF;
END $$;

-- Create index on tenant_id + status
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_mc_requests_tenant_status') THEN
        CREATE INDEX idx_mc_requests_tenant_status ON maker_checker_requests(tenant_id, status);
    END IF;
END $$;

-- Create index on action_code
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_requests_action_code') THEN
        CREATE INDEX idx_maker_checker_requests_action_code ON maker_checker_requests(action_code);
    END IF;
END $$;

-- Add foreign key constraint
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_maker_checker_requests_initiator') THEN
        ALTER TABLE maker_checker_requests 
            ADD CONSTRAINT fk_maker_checker_requests_initiator 
            FOREIGN KEY (initiator_user_id) REFERENCES users(id) ON DELETE CASCADE;
    END IF;
END $$;
