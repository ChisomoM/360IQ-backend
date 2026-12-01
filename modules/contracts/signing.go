package contracts

import (
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RecordSigned is the one place a contract becomes Signed. 360IQ e-signature
// calls it when everyone has signed: the signing date is saved as a confirmed
// term (so it reaches key dates and lead_signals through the usual path), and
// the sealed version becomes the version the contract was read from, so the
// contract is not flagged as changed. It is safe to call again.
//
// Later: a contract with a deal gets a timeline entry here (Deals).
func (s *Service) RecordSigned(db *gorm.DB, tenantID string, contractID uuid.UUID, signedAt time.Time, by uuid.UUID, version int, fileHash string) error {
	day := signedAt.UTC().Format("2006-01-02")
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var c models.Contract
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, contractID).First(&c).Error; err != nil {
			return ErrNotFound
		}
		var same int64
		clean(tx).Model(&models.ContractTerm{}).Where("tenant_id = ? AND contract_id = ? AND key = ? AND source = ? AND review = ? AND user_value = ?",
			tenantID, contractID, TermSignedDate, SourceUser, ReviewConfirmed, day).Count(&same)
		if same == 0 {
			// a signing date typed or recorded earlier is replaced by this one
			if err := clean(tx).Model(&models.ContractTerm{}).
				Where("tenant_id = ? AND contract_id = ? AND key = ? AND source = ? AND review <> ?", tenantID, contractID, TermSignedDate, SourceUser, ReviewRejected).
				Update("review", ReviewRejected).Error; err != nil {
				return err
			}
			now := s.Now()
			u := by
			row := models.ContractTerm{
				TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
				ContractID:      contractID, Key: TermSignedDate, Source: SourceUser, UserValue: day,
				Quote: "Signed by everyone through 360IQ e-signature", Confidence: 1, Review: ReviewConfirmed, ReviewedBy: &u, ReviewedAt: &now,
			}
			if err := clean(tx).Create(&row).Error; err != nil {
				return err
			}
		}
		upd := map[string]interface{}{}
		if version > 0 {
			upd["document_version"] = version
		}
		if fileHash != "" {
			upd["file_hash"] = fileHash
		}
		if len(upd) > 0 {
			if err := clean(tx).Model(&models.Contract{}).Where("id = ?", contractID).Updates(upd).Error; err != nil {
				return err
			}
		}
		if err := s.recompute(tx, tenantID, contractID); err != nil {
			return err
		}
		if err := s.syncSignals(tx, tenantID, contractID); err != nil {
			return err
		}
		return audit(tx, profiles.Actor{TenantID: tenantID}, "CONTRACT_SIGNED", contractID, map[string]interface{}{"signed_date": day, "document_version": version})
	})
}
