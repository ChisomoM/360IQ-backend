package maker_checker

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate creates the maker-checker tables and indexes. It is idempotent and
// runs after db.RunMigrations.
//
//   - A rule is unique per tenant and action among rules that are not deleted,
//     so a deleted rule's action can get a new rule. Production already has this
//     index from the SQL migrations; a database built by AutoMigrate alone gets
//     a full unique index, which is replaced.
//   - Approvals recorded before creates were stamped with the tenant have an
//     empty tenant_id; they take the tenant of their request.
//   - One person answers a request once. The decision code locks the request
//     row, which already guarantees it; the unique index is a second guard. It is
//     only created when no duplicates exist, so old data cannot stop the server.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.MakerCheckerRule{}, &models.MakerCheckerRequest{}, &models.MakerCheckerApproval{}); err != nil {
		return fmt.Errorf("maker_checker automigrate: %w", err)
	}
	for _, stmt := range []string{
		`DO $$
		BEGIN
			IF EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = current_schema()
				AND indexname = 'idx_mc_rules_tenant_action' AND indexdef NOT LIKE '% WHERE %') THEN
				DROP INDEX idx_mc_rules_tenant_action;
			END IF;
		END $$`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_mc_rules_tenant_action
			ON maker_checker_rules (tenant_id, action_code) WHERE deleted_at IS NULL`,
		`UPDATE maker_checker_approvals a SET tenant_id = r.tenant_id
			FROM maker_checker_requests r
			WHERE a.request_id = r.id AND a.tenant_id = '' AND r.tenant_id <> ''`,
		`DO $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM maker_checker_approvals WHERE deleted_at IS NULL
				GROUP BY request_id, approver_user_id HAVING COUNT(*) > 1) THEN
				CREATE UNIQUE INDEX IF NOT EXISTS ux_mc_approvals_request_approver
					ON maker_checker_approvals (request_id, approver_user_id) WHERE deleted_at IS NULL;
			END IF;
		END $$`,
		`CREATE INDEX IF NOT EXISTS ix_mc_requests_tenant_created ON maker_checker_requests (tenant_id, created_at DESC)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("maker_checker index: %w", err)
		}
	}
	return nil
}
