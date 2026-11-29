package contracts

import (
	"fmt"
	"io"

	"backend/models"
	"backend/services"

	"gorm.io/gorm"
)

// Migrate creates the ContractIQ tables and lets lead_signals hold contract
// signals. It is idempotent and runs after captures.Migrate.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Contract{}, &models.ContractSigner{}, &models.ContractTerm{}, &models.ContractAlert{}, &models.LeadSignal{}); err != nil {
		return fmt.Errorf("contractiq automigrate: %w", err)
	}
	for _, stmt := range []string{
		// one contract per document
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_contracts_document ON contracts (tenant_id, document_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_contracts_stage ON contracts (stage, stage_started_at)`,
		// one reminder per person, contract, date and window
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_contract_alerts_once ON contract_alerts (contract_id, user_id, kind, due_date, lead_days) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS ix_contract_alerts_user ON contract_alerts (tenant_id, user_id, read_at, due_date)`,
		// signals from contracts: capture_id is empty and one row per term
		`ALTER TABLE lead_signals ALTER COLUMN capture_id DROP NOT NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_lead_signals_contract_item ON lead_signals (contract_id, item_id) WHERE contract_id IS NOT NULL AND deleted_at IS NULL`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("contractiq index: %w", err)
		}
	}
	return nil
}

// UploadFiles reads document files through the existing upload service, from
// the tenant's bucket, the same place the document flow stored them.
type UploadFiles struct{ Upload *services.UploadService }

func (f UploadFiles) Read(tenantID, path string) ([]byte, error) {
	obj, err := f.Upload.GetFile(tenantID, path)
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("file larger than 50 MB")
	}
	return data, nil
}

const maxFileBytes = 50 << 20
