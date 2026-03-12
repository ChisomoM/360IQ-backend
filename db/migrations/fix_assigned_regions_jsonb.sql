-- Fix assigned_regions field for existing users
-- This migration ensures all NULL or invalid JSON values are set to empty array

-- Update existing NULL or empty string values to valid JSON array
UPDATE users 
SET assigned_regions = '[]'::jsonb 
WHERE assigned_regions IS NULL OR assigned_regions::text = '';

-- Set default value for the column to prevent future issues
ALTER TABLE users 
ALTER COLUMN assigned_regions SET DEFAULT '[]'::jsonb;

-- Make the column NOT NULL since it should always have a value
ALTER TABLE users 
ALTER COLUMN assigned_regions SET NOT NULL;

-- Add a check constraint to ensure valid JSON arrays only
ALTER TABLE users 
ADD CONSTRAINT check_assigned_regions_is_array 
CHECK (jsonb_typeof(assigned_regions) = 'array');

-- Comment for documentation
COMMENT ON COLUMN users.assigned_regions IS 'JSON array of region codes assigned to the user for governance. Always defaults to empty array []';
