-- Add new document states: in_review, changes_requested, signed
-- Update status column constraint to include new valid states
-- This migration is idempotent

-- Drop old constraint if it exists and re-create with new states
DO $$
BEGIN
    -- Drop existing constraint if it exists
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'ck_documents_valid_status') THEN
        ALTER TABLE documents DROP CONSTRAINT ck_documents_valid_status;
    END IF;

    -- Add new constraint with all valid statuses
    -- Valid states: active, archived, deleted, approved, rejected, in_review, changes_requested, signed
    ALTER TABLE documents
        ADD CONSTRAINT ck_documents_valid_status
        CHECK (status IN ('active', 'archived', 'deleted', 'approved', 'rejected', 'in_review', 'changes_requested', 'signed'));

EXCEPTION WHEN OTHERS THEN
    -- If constraint already exists with correct definition, ignore
    NULL;
END $$;

-- Create index on status for better query performance on workflow states
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_documents_status_workflow') THEN
        CREATE INDEX idx_documents_status_workflow
            ON documents(status)
            WHERE status IN ('in_review', 'changes_requested', 'approved', 'rejected');
    END IF;
END $$;
