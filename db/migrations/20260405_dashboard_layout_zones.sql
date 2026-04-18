-- Add layout_zone field to dashboard_card_definitions
ALTER TABLE dashboard_card_definitions
ADD COLUMN layout_zone VARCHAR(20) NOT NULL DEFAULT 'middle';

-- Create index for efficient zone queries
CREATE INDEX IF NOT EXISTS idx_dashboard_cards_zone ON dashboard_card_definitions(tenant_id, layout_zone);

-- Rollback: 
-- DROP INDEX IF EXISTS idx_dashboard_cards_zone;
-- ALTER TABLE dashboard_card_definitions DROP COLUMN layout_zone;
