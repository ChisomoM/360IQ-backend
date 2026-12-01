package captures

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the CaptureIQ tables and indexes. It is idempotent and safe to
// run on every start. It needs the ProfileIQ tables only for the references in
// the data it writes later, so it may run before or after profiles.Migrate.
func Migrate(db *gorm.DB) error {
	// An existing lead_signals table is changed with explicit SQL before AutoMigrate
	// runs, so AutoMigrate never tries to add a NOT NULL column to rows that have none.
	if db.Migrator().HasTable(&models.LeadSignal{}) {
		for _, stmt := range []string{
			`ALTER TABLE lead_signals ADD COLUMN IF NOT EXISTS origin_kind text`,
			`ALTER TABLE lead_signals ADD COLUMN IF NOT EXISTS origin_id uuid`,
			// rows ContractIQ wrote before origins existed have no capture_id: they come from their contract
			`ALTER TABLE lead_signals ADD COLUMN IF NOT EXISTS contract_id uuid`,
			`UPDATE lead_signals SET origin_kind = 'CONTRACT', origin_id = contract_id WHERE (origin_kind IS NULL OR origin_kind = '') AND contract_id IS NOT NULL`,
			`UPDATE lead_signals SET origin_kind = 'CAPTURE', origin_id = capture_id WHERE origin_kind IS NULL OR origin_kind = ''`,
			`ALTER TABLE lead_signals ALTER COLUMN origin_kind SET NOT NULL`,
			`ALTER TABLE lead_signals ALTER COLUMN origin_id SET NOT NULL`,
			`ALTER TABLE lead_signals ALTER COLUMN capture_id DROP NOT NULL`,
			`DROP INDEX IF EXISTS ux_lead_signals_item`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				return fmt.Errorf("captureiq lead_signals origin: %w", err)
			}
		}
	}
	if err := db.AutoMigrate(&models.Capture{}, &models.LeadSignal{}); err != nil {
		return fmt.Errorf("captureiq automigrate: %w", err)
	}
	for _, stmt := range []string{
		// a signal is unique per origin and item, also when it has no capture
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_lead_signals_origin_item ON lead_signals (tenant_id, origin_kind, origin_id, item_id)`,
		`DROP INDEX IF EXISTS ux_lead_signals_item`,
		// one capture per client key and user: makes create calls idempotent
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_captures_client_key ON captures (tenant_id, created_by, client_key) WHERE client_key <> '' AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_captures_inbox ON captures (tenant_id, status, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS ix_captures_media_due ON captures (media_delete_after) WHERE media_key <> '' AND media_deleted_at IS NULL`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("captureiq index: %w", err)
		}
	}
	return nil
}
