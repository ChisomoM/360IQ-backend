package db

import (
	"backend/models"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// migrateOnboardingRequests creates or updates the onboarding_requests table.
//
// Tenants that predate onboarding have no record, and the OnboardingGate would
// block them, so they are marked ACTIVE when the table is first created. This
// must not run again: later tenants without a record have to go through review.
// Creation and backfill share a transaction so neither can land without the other.
func migrateOnboardingRequests(db *gorm.DB, logger *zap.SugaredLogger) error {
	if db.Migrator().HasTable(&models.OnboardingRequest{}) {
		return db.AutoMigrate(&models.OnboardingRequest{})
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.OnboardingRequest{}); err != nil {
			return err
		}
		logger.Info("Marking existing tenants as onboarded...")
		return backfillActiveOnboarding(tx, "")
	})
}

// backfillActiveOnboarding adds an ACTIVE record for tenants that have none, or
// only for tenantID when given. Existing records are never changed. users.tenant_id
// is included because legacy tenants are identified there by slug, not by uuid.
func backfillActiveOnboarding(db *gorm.DB, tenantID string) error {
	return db.Exec(`
INSERT INTO onboarding_requests (
	id, created_at, updated_at, tenant_id, company_name, company_type,
	registration_number, location, district, province, contact_email,
	contact_phone, state, submitted_at, reviewed_at,
	industry_verticals, integrations_config, review_notes, admin_notes, info_requested_fields
)
SELECT gen_random_uuid(), now(), now(), ids.tenant_id,
	COALESCE(t.name, ids.tenant_id), COALESCE(NULLIF(t.type, ''), 'company'),
	'PRE-ONBOARDING', 'Not specified', 'Not specified', 'Not specified',
	COALESCE((
		SELECT u.email FROM users u
		WHERE u.tenant_id = ids.tenant_id AND u.deleted_at IS NULL
			AND u.role_slug IN ('super_admin', 'admin')
		ORDER BY u.created_at LIMIT 1
	), ''),
	'Not specified', 'ACTIVE', now(), now(), '', '', '', '', ''
FROM (
	SELECT id::text AS tenant_id FROM tenants WHERE deleted_at IS NULL
	UNION
	SELECT tenant_id FROM users WHERE deleted_at IS NULL
) ids
JOIN LATERAL (
	SELECT name, type FROM tenants
	WHERE deleted_at IS NULL
		AND (id::text = ids.tenant_id OR LOWER(name) = LOWER(ids.tenant_id))
	LIMIT 1
) t ON true
WHERE (? = '' OR ids.tenant_id = ?)
ON CONFLICT (tenant_id) DO NOTHING`, tenantID, tenantID).Error
}
