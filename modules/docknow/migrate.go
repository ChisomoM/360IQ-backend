package docknow

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// SearchConfig is the PostgreSQL text search configuration used for the
// generated search column and for queries. English stemming lets "contracts"
// match "contract", which matters more for business documents than exact word
// forms. Names and codes still match because English keeps unknown words as
// they are (lowercased).
const SearchConfig = "english"

// Migrate creates document_pages and document_files with their indexes. It is
// idempotent and safe to run on every start. Run it after the documents table
// exists.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.DocumentPage{}, &models.DocumentFile{}); err != nil {
		return fmt.Errorf("docknow automigrate: %w", err)
	}
	stmts := []string{
		// Generated from the page text, so it can never drift from it.
		`ALTER TABLE document_pages ADD COLUMN IF NOT EXISTS search tsvector
			GENERATED ALWAYS AS (to_tsvector('` + SearchConfig + `'::regconfig, coalesce(text, ''))) STORED`,
		`CREATE INDEX IF NOT EXISTS ix_document_pages_search ON document_pages USING GIN (search)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_document_pages_version_page
			ON document_pages (tenant_id, document_id, version, page)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_document_files_version
			ON document_files (tenant_id, document_id, version)`,
	}
	for _, q := range stmts {
		if err := db.Exec(q).Error; err != nil {
			return fmt.Errorf("docknow migrate: %w", err)
		}
	}
	return nil
}
