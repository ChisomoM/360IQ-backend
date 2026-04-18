-- Fix AuditLog User foreign key to be optional (ON DELETE SET NULL)
-- This allows audit logs to be created even if user lookups fail

-- Drop existing foreign key if it exists
ALTER TABLE IF EXISTS audit_logs 
DROP CONSTRAINT IF EXISTS fk_audit_logs_user;

-- Add new foreign key with ON DELETE SET NULL
ALTER TABLE audit_logs
ADD CONSTRAINT fk_audit_logs_user 
FOREIGN KEY (user_id) 
REFERENCES users(id) 
ON DELETE SET NULL;

-- Rollback:
-- ALTER TABLE audit_logs DROP CONSTRAINT fk_audit_logs_user;
