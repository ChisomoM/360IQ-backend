package deals

import (
	"fmt"

	"backend/models"
	"backend/modules/profiles"

	"gorm.io/gorm"
)

// Migrate creates the deal tables, adds deal_id to the shared timeline and
// deal_ref to contracts, and links contracts whose typed deal id lines up with
// a deal. It is idempotent and runs after profiles, captures and contracts migrate.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&models.Deal{}, &models.DealContact{}, &models.DealStage{}, &models.DealStageChange{},
		&models.DealLossReason{}, &models.DealSettings{}, &models.CurrencyRate{}, &models.DealAnswer{},
		&models.ProfileInteraction{}, &models.Contract{},
	); err != nil {
		return fmt.Errorf("deals automigrate: %w", err)
	}
	for _, stmt := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deals_reference ON deals (tenant_id, reference)`,
		`CREATE INDEX IF NOT EXISTS ix_deals_list ON deals (tenant_id, stage_id, updated_at DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_deals_owner ON deals (tenant_id, owner_id) WHERE deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deal_contacts_main ON deal_contacts (deal_id) WHERE is_main AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_deal_contacts_deal ON deal_contacts (tenant_id, deal_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deal_stages_key ON deal_stages (tenant_id, key)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deal_stages_kind ON deal_stages (tenant_id, kind) WHERE kind <> 'OPEN' AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_deal_stage_changes_deal ON deal_stage_changes (tenant_id, deal_id, moved_at)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deal_settings_tenant ON deal_settings (tenant_id) WHERE deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_currency_rates_day ON currency_rates (tenant_id, currency, effective_date) WHERE deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deals_external_ref ON deals (tenant_id, upper(regexp_replace(external_ref, '\s', '', 'g'))) WHERE external_ref <> '' AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_deals_client_key ON deals (tenant_id, created_by, client_key) WHERE client_key <> '' AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_deals_capture ON deals (tenant_id, lead_capture_id) WHERE lead_capture_id IS NOT NULL AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_profile_interactions_deal ON profile_interactions (tenant_id, deal_id, occurred_at DESC) WHERE deal_id IS NOT NULL`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("deals index: %w", err)
		}
	}
	return LinkTypedContracts(db)
}

// LinkTypedContracts links every unlinked contract whose typed deal id equals a
// deal's reference or external ref (case and spaces ignored) and whose company is
// the deal's. It never links across companies and never guesses on titles.
// Contracts that do not line up keep their typed id until someone picks the deal.
func LinkTypedContracts(db *gorm.DB) error {
	return db.Exec(`UPDATE contracts c SET deal_ref = d.id, updated_at = now()
		FROM deals d
		WHERE c.deal_ref IS NULL AND c.deleted_at IS NULL AND d.deleted_at IS NULL
		AND d.tenant_id = c.tenant_id AND d.account_id = c.account_id
		AND c.deal_id <> '' AND upper(regexp_replace(c.deal_id, '\s', '', 'g')) IN (upper(d.reference), upper(regexp_replace(d.external_ref, '\s', '', 'g')))`).Error
}

// Register connects deals to the modules it builds on. Call it once at start.
func Register() {
	// deal entries on person and company timelines follow deal access
	// (entries of deleted deals are hidden from everyone)
	profiles.DealEntriesVisible = func(db *gorm.DB, pa profiles.Actor) *gorm.DB {
		if pa.User == nil {
			return VisibleDealIDs(db, Actor{Actor: pa})
		}
		return VisibleDealIDs(db, ActorFor(db, pa))
	}
}
