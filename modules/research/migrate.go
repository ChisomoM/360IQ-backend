package research

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the report tables. db is the migration connection. The
// partial unique index allows one unfinished report per company, whatever
// races the start code may lose.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.ResearchReport{}, &models.ResearchSection{}, &models.ResearchFinding{},
		&models.ResearchBrief{}, &models.ResearchSettings{}); err != nil {
		return fmt.Errorf("research: migrate: %w", err)
	}
	for _, q := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_research_reports_running ON research_reports (tenant_id, company_id)
			WHERE status = 'RUNNING' AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_research_reports_company ON research_reports (tenant_id, company_id, created_at DESC)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			return fmt.Errorf("research: migrate: %w", err)
		}
	}
	return nil
}
