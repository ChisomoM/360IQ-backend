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
		if err := db.AutoMigrate(&models.OnboardingRequest{}); err != nil {
			return err
		}
		return backfillOnce(db, logger)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.OnboardingRequest{}); err != nil {
			return err
		}
		logger.Info("Marking existing tenants as onboarded...")
		if err := backfillActiveOnboarding(tx, ""); err != nil {
			return err
		}
		return markDone(tx)
	})
}

const onboardingMarker = "onboarding_backfill_v1"

func markDone(db *gorm.DB) error {
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_markers (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`).Error; err != nil {
		return err
	}
	return db.Exec(`INSERT INTO schema_markers (name) VALUES (?) ON CONFLICT DO NOTHING`, onboardingMarker).Error
}

// backfillOnce covers databases where onboarding_requests already existed before
// the backfill did. It runs a single time (a marker row records that), and only
// for tenants created before the earliest onboarding request, so a tenant that
// signed up after onboarding launched is never approved automatically. With no
// requests at all every existing tenant is onboarded. Existing records are never changed.
func backfillOnce(db *gorm.DB, logger *zap.SugaredLogger) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_markers (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`).Error; err != nil {
			return err
		}
		var done int64
		if err := tx.Raw(`SELECT COUNT(*) FROM schema_markers WHERE name = ?`, onboardingMarker).Scan(&done).Error; err != nil {
			return err
		}
		if done > 0 {
			return nil
		}
		logger.Info("Marking tenants that predate onboarding as onboarded (one time)...")
		if err := backfillWithCutoff(tx, "", true); err != nil {
			return err
		}
		return markDone(tx)
	})
}

// backfillActiveOnboarding adds an ACTIVE record for tenants that have none, or
// only for tenantID when given. Existing records are never changed. users.tenant_id
// is included because legacy tenants are identified there by slug, not by uuid.
func backfillActiveOnboarding(db *gorm.DB, tenantID string) error {
	return backfillWithCutoff(db, tenantID, false)
}

// backfillWithCutoff is backfillActiveOnboarding; with cutoff set, only tenants created before the
// earliest onboarding request are covered (all of them when there is no request yet).
func backfillWithCutoff(db *gorm.DB, tenantID string, cutoff bool) error {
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
	SELECT name, type, created_at FROM tenants
	WHERE deleted_at IS NULL
		AND (id::text = ids.tenant_id OR LOWER(name) = LOWER(ids.tenant_id))
	LIMIT 1
) t ON true
WHERE (? = '' OR ids.tenant_id = ?)
	AND (NOT ? OR t.created_at < COALESCE((SELECT MIN(created_at) FROM onboarding_requests), 'infinity'::timestamptz))
ON CONFLICT (tenant_id) DO NOTHING`, tenantID, tenantID, cutoff).Error
}
