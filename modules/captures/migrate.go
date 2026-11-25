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
	if err := db.AutoMigrate(&models.Capture{}, &models.LeadSignal{}); err != nil {
		return fmt.Errorf("captureiq automigrate: %w", err)
	}
	for _, stmt := range []string{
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
