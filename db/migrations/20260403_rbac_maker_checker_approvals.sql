-- RBAC Redesign: Create maker_checker_approvals table
-- This migration is idempotent

CREATE TABLE IF NOT EXISTS maker_checker_approvals (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    request_id UUID NOT NULL,
    approver_user_id UUID NOT NULL,
    approved BOOLEAN NOT NULL,
    comment TEXT,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMP WITH TIME ZONE
);

-- Create index on tenant_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_approvals_tenant_id') THEN
        CREATE INDEX idx_maker_checker_approvals_tenant_id ON maker_checker_approvals(tenant_id);
    END IF;
END $$;

-- Create index on request_id
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_maker_checker_approvals_request_id') THEN
        CREATE INDEX idx_maker_checker_approvals_request_id ON maker_checker_approvals(request_id);
    END IF;
END $$;

-- Create composite index on request_id + approver_user_id for deduplication
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_mc_approvals_request_approver') THEN
        CREATE INDEX idx_mc_approvals_request_approver 
            ON maker_checker_approvals(request_id, approver_user_id);
    END IF;
END $$;

-- Add foreign key constraints
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_maker_checker_approvals_request') THEN
        ALTER TABLE maker_checker_approvals 
            ADD CONSTRAINT fk_maker_checker_approvals_request 
            FOREIGN KEY (request_id) REFERENCES maker_checker_requests(id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_maker_checker_approvals_approver') THEN
        ALTER TABLE maker_checker_approvals 
            ADD CONSTRAINT fk_maker_checker_approvals_approver 
            FOREIGN KEY (approver_user_id) REFERENCES users(id) ON DELETE CASCADE;
    END IF;
END $$;
