package hr

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the HR tables and their tenant indexes. It is idempotent and
// runs after db.RunMigrations. Applications made before they had a tenant keep
// an empty tenant_id and are not shown to any tenant.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.StaffProfile{}, &models.LeaveRequest{}, &models.StaffApplication{}); err != nil {
		return fmt.Errorf("hr automigrate: %w", err)
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS ix_staff_applications_tenant_status ON staff_applications (tenant_id, status, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS ix_leave_requests_tenant_staff ON leave_requests (tenant_id, staff_id, created_at DESC)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("hr index: %w", err)
		}
	}
	return nil
}
