-- Add performance indexes for department details queries
-- These indexes optimize the statistics computation and user list queries
-- This migration is idempotent

-- Index on (department_id, deleted_at) for fast membership queries (already added in phase 1)
-- Index on (department_id, is_dept_head) for fast head-count queries (already added in phase 1)

-- Step 1: Create index on (user_id, department_id) for fast permission lookups
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_dept_user_perms_user_dept') THEN
        CREATE INDEX idx_dept_user_perms_user_dept 
            ON department_user_permissions(user_id, department_id) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 2: Create index on documents(department_id, status, deleted_at) for status-filtered queries
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_documents_dept_status_deleted') THEN
        CREATE INDEX idx_documents_dept_status_deleted 
            ON documents(department_id, status, deleted_at);
    END IF;
END $$;

-- Step 3: Verify index on documents(department_id, deleted_at) exists (for document count queries)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_documents_dept_deleted') THEN
        CREATE INDEX idx_documents_dept_deleted 
            ON documents(department_id, deleted_at);
    END IF;
END $$;

-- Step 4: Verify index on users(tenant_id, first_name, last_name, email) for global search
-- Note: This is a broader index that helps search operations
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_users_tenant_name_email') THEN
        CREATE INDEX idx_users_tenant_name_email 
            ON users(tenant_id, first_name, last_name, email);
    END IF;
END $$;

-- Step 5: Create index on document_workflows(document_id, status) for status aggregations
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_document_workflows_doc_status') THEN
        CREATE INDEX idx_document_workflows_doc_status 
            ON document_workflows(document_id, status);
    END IF;
END $$;
