package profiles

import (
	"github.com/google/uuid"
	"fmt"

	"backend/models"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Migrate prepares the schema and data for ProfileIQ. It is idempotent and safe
// to run on every start:
//
//   - creates/updates the profile tables and the new account/contact columns
//   - makes contacts.account_id nullable and stops company deletion cascading to people
//   - adds partial unique indexes (one active link per person and company, one document link)
//   - fills the normalised matching columns for existing rows
//   - turns every existing contacts.account_id into a first person-company link
func Migrate(db *gorm.DB, logger *zap.SugaredLogger) error {
	if err := db.AutoMigrate(
		&models.Account{}, &models.BusinessUnit{}, &models.Contact{},
		&models.PersonCompanyLink{}, &models.ProfileFieldValue{}, &models.ProfileInteraction{},
		&models.CompanyDocument{}, &models.ProfileMerge{}, &models.PossibleDuplicate{},
	); err != nil {
		return fmt.Errorf("profileiq automigrate: %w", err)
	}
	if err := db.Exec(`ALTER TABLE contacts ALTER COLUMN account_id DROP NOT NULL`).Error; err != nil {
		return fmt.Errorf("make contacts.account_id nullable: %w", err)
	}
	if err := relaxContactAccountFK(db); err != nil {
		return err
	}
	for _, stmt := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_person_company_links_active ON person_company_links (tenant_id, contact_id, account_id) WHERE end_date IS NULL AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_company_documents_link ON company_documents (tenant_id, account_id, document_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_profile_interactions_contact ON profile_interactions (tenant_id, contact_id, occurred_at DESC)`,
		`CREATE INDEX IF NOT EXISTS ix_profile_interactions_account ON profile_interactions (tenant_id, account_id, occurred_at DESC)`,
		`CREATE INDEX IF NOT EXISTS ix_contacts_tenant_norm_email ON contacts (tenant_id, normalized_email)`,
		`CREATE INDEX IF NOT EXISTS ix_contacts_tenant_norm_phone ON contacts (tenant_id, normalized_phone)`,
		`CREATE INDEX IF NOT EXISTS ix_accounts_tenant_domain ON accounts (tenant_id, domain)`,
		`CREATE INDEX IF NOT EXISTS ix_accounts_tenant_norm_name ON accounts (tenant_id, normalized_name)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("profileiq index: %w", err)
		}
	}
	if err := backfillNormalised(db); err != nil {
		return err
	}
	res := db.Exec(`INSERT INTO person_company_links (id, created_at, updated_at, tenant_id, contact_id, account_id, title, department, start_date, is_primary)
		SELECT gen_random_uuid(), now(), now(), c.tenant_id, c.id, c.account_id, COALESCE(c.job_title, ''), COALESCE(c.department, ''), c.created_at::date, true
		FROM contacts c
		JOIN accounts a ON a.id = c.account_id AND a.tenant_id = c.tenant_id
		WHERE c.account_id IS NOT NULL AND c.deleted_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM person_company_links l WHERE l.contact_id = c.id AND l.account_id = c.account_id AND l.deleted_at IS NULL)`)
	if res.Error != nil {
		return fmt.Errorf("backfill person-company links: %w", res.Error)
	}
	if res.RowsAffected > 0 && logger != nil {
		logger.Infof("ProfileIQ: created %d person-company links from existing contacts", res.RowsAffected)
	}
	return nil
}

// relaxContactAccountFK replaces any ON DELETE CASCADE foreign key from
// contacts.account_id to accounts with ON DELETE SET NULL, so removing a
// company can never delete people.
func relaxContactAccountFK(db *gorm.DB) error {
	var names []string
	if err := db.Raw(`SELECT c.conname FROM pg_constraint c
		WHERE c.conrelid = 'contacts'::regclass AND c.confrelid = 'accounts'::regclass AND c.contype = 'f' AND c.confdeltype = 'c'`).Scan(&names).Error; err != nil {
		return fmt.Errorf("inspect contacts foreign keys: %w", err)
	}
	for _, n := range names {
		if err := db.Exec(fmt.Sprintf(`ALTER TABLE contacts DROP CONSTRAINT "%s"`, n)).Error; err != nil {
			return fmt.Errorf("drop cascading foreign key %s: %w", n, err)
		}
	}
	var remaining int64
	if err := db.Raw(`SELECT COUNT(*) FROM pg_constraint c WHERE c.conrelid = 'contacts'::regclass AND c.confrelid = 'accounts'::regclass AND c.contype = 'f'`).Scan(&remaining).Error; err != nil {
		return err
	}
	if remaining == 0 {
		return db.Exec(`ALTER TABLE contacts ADD CONSTRAINT fk_accounts_contacts FOREIGN KEY (account_id) REFERENCES accounts(id) ON DELETE SET NULL`).Error
	}
	return nil
}

// backfillNormalised fills normalised columns for rows created before ProfileIQ.
// It does not touch updated_at.
func backfillNormalised(db *gorm.DB) error {
	for {
		var rows []models.Contact
		if err := db.Unscoped().Where("COALESCE(normalized_name, '') = '' AND COALESCE(normalized_email, '') = '' AND COALESCE(normalized_phone, '') = '' AND (COALESCE(first_name, '') <> '' OR COALESCE(last_name, '') <> '' OR COALESCE(email, '') <> '' OR COALESCE(phone, '') <> '' OR COALESCE(mobile, '') <> '')").
			Limit(500).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for i := range rows {
			recomputeContact(&rows[i])
			if rows[i].NormalizedName == "" && rows[i].NormalizedEmail == "" && rows[i].NormalizedPhone == "" {
				rows[i].NormalizedName = "-" // unparseable; mark done so the loop ends
			}
			if err := db.Unscoped().Model(&models.Contact{}).Where("id = ?", rows[i].ID).UpdateColumns(map[string]interface{}{
				"normalized_email": rows[i].NormalizedEmail, "normalized_phone": rows[i].NormalizedPhone, "normalized_name": rows[i].NormalizedName,
			}).Error; err != nil {
				return err
			}
		}
	}
	// Mobile numbers became searchable later, and "+260 (0)..." numbers were once normalised
	// wrongly. One pass over the affected rows by id: every row is visited once, whatever it holds.
	{
		last := uuid.Nil
		for {
			var rows []models.Contact
			if err := db.Unscoped().
				Where("id > ? AND ((COALESCE(mobile, '') <> '' AND COALESCE(normalized_mobile, '') = '') OR normalized_phone LIKE '+2600%')", last).
				Order("id").Limit(500).Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for i := range rows {
				last = rows[i].ID
				recomputeContact(&rows[i])
				if rows[i].NormalizedMobile == "" {
					rows[i].NormalizedMobile = "-" // not a number: marked so it is not looked at again
				}
				if err := db.Unscoped().Model(&models.Contact{}).Where("id = ?", rows[i].ID).UpdateColumns(map[string]interface{}{
					"normalized_phone": rows[i].NormalizedPhone, "normalized_mobile": rows[i].NormalizedMobile,
				}).Error; err != nil {
					return err
				}
			}
		}
	}
	for {
		var rows []models.Account
		if err := db.Unscoped().Where("COALESCE(normalized_name, '') = ''").Limit(500).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for i := range rows {
			recomputeAccount(&rows[i])
			if rows[i].NormalizedName == "" {
				rows[i].NormalizedName = "-"
			}
			if err := db.Unscoped().Model(&models.Account{}).Where("id = ?", rows[i].ID).UpdateColumns(map[string]interface{}{
				"normalized_name": rows[i].NormalizedName, "normalized_phone": rows[i].NormalizedPhone, "domain": rows[i].Domain,
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
