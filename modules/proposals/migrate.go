package proposals

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the proposals table and its indexes. It is idempotent and
// safe to run on every start. Decisions are audited in the existing
// audit_logs table, which the main migrations create.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Proposal{}); err != nil {
		return fmt.Errorf("proposals automigrate: %w", err)
	}
	for _, stmt := range []string{
		// the review inbox: open proposals for a subject
		`CREATE INDEX IF NOT EXISTS ix_proposals_inbox ON proposals (tenant_id, status, subject_kind, subject_id)`,
		// duplicate merge and denied-claim suppression
		`CREATE INDEX IF NOT EXISTS ix_proposals_fingerprint ON proposals (tenant_id, fingerprint)`,
		// the purge job
		`CREATE INDEX IF NOT EXISTS ix_proposals_purge_due ON proposals (expires_at) WHERE status = 'DENIED' AND purged_at IS NULL`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("proposals index: %w", err)
		}
	}
	return nil
}
