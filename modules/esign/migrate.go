package esign

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the external signing tables. It is idempotent.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.ESignEnvelope{}, &models.ESignRecipient{}, &models.ESignField{}, &models.ESignEvent{}, &models.ESignNotification{}); err != nil {
		return fmt.Errorf("esign automigrate: %w", err)
	}
	for _, stmt := range []string{
		// the audit trail is an ordered chain per envelope
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_esign_events_seq ON esign_events (envelope_id, seq)`,
		// a link token belongs to one recipient
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_esign_recipients_token ON esign_recipients (token_hash) WHERE token_hash <> ''`,
		// one request out for signature per document at a time
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_esign_envelopes_active_doc ON esign_envelopes (tenant_id, document_id)
			WHERE status IN ('SENT','VIEWED','PARTIALLY_SIGNED') AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_esign_envelopes_final_hash ON esign_envelopes (final_hash) WHERE final_hash <> ''`,
		`CREATE INDEX IF NOT EXISTS ix_esign_envelopes_pending_completion ON esign_envelopes (completed_at) WHERE completed_at IS NOT NULL AND copies_sent_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_esign_notifications_user ON esign_notifications (tenant_id, user_id, read_at, created_at)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("esign index: %w", err)
		}
	}
	return nil
}
