-- Migration: Remove resource_type from maker_checker_rules
-- Relation: Action code now fully encapsulates resource type (e.g., "user.delete")
-- Date: 2025-04-15

-- Drop the old unique index that includes resource_type
DROP INDEX IF EXISTS idx_mc_rules_tenant_action;

-- Remove the resource_type column
ALTER TABLE maker_checker_rules DROP COLUMN IF EXISTS resource_type;

-- Create new unique index without resource_type
-- Now action_code alone (with tenant_id) uniquely identifies the rule
CREATE UNIQUE INDEX idx_mc_rules_tenant_action 
    ON maker_checker_rules(tenant_id, action_code) 
    WHERE deleted_at IS NULL;
