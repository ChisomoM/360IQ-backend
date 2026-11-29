package llm

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the ai_calls table and its indexes. It is idempotent and safe
// to run on every start.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.AICall{}); err != nil {
		return fmt.Errorf("llm automigrate: %w", err)
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS ix_ai_calls_tenant_at ON ai_calls (tenant_id, at)`).Error; err != nil {
		return fmt.Errorf("llm index: %w", err)
	}
	return nil
}
