-- Add the missing tenant_id column for multi-tenancy support and backfill with correct tenant IDs
DO $$
BEGIN
    -- Add the column if it doesn't exist
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'user_departments' AND column_name = 'tenant_id') THEN
        ALTER TABLE user_departments ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
    END IF;
    
    -- Backfill tenant_id from the related users table (ensures correct tenant scoping)
    -- Assumes user_departments.user_id references users.id
    UPDATE user_departments 
    SET tenant_id = u.tenant_id 
    FROM users u 
    WHERE user_departments.user_id = u.id 
      AND (user_departments.tenant_id = '' OR user_departments.tenant_id IS NULL);
END $$;
