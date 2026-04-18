-- Add is_dept_head flag to user_departments table for department-specific head assignment
-- This allows multiple users to be marked as heads of a single department
-- (unlike the legacy Department.HeadOfDeptID which supported only one head)
-- This migration is idempotent

-- Step 1: Add is_dept_head column if it doesn't exist
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'is_dept_head') THEN
        ALTER TABLE user_departments ADD COLUMN is_dept_head BOOLEAN DEFAULT false NOT NULL;
    END IF;
END $$;

-- Step 2: Create index on (department_id, is_dept_head) for fast head-count queries
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_dept_id_is_head') THEN
        CREATE INDEX idx_user_departments_dept_id_is_head 
            ON user_departments(department_id, is_dept_head) 
            WHERE deleted_at IS NULL;
    END IF;
END $$;

-- Step 3: Create index on (department_id, deleted_at) for fast membership queries
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'idx_user_departments_dept_id_deleted') THEN
        CREATE INDEX idx_user_departments_dept_id_deleted 
            ON user_departments(department_id, deleted_at);
    END IF;
END $$;
