package contracts

import (
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SignalTrust is how far ValueIQ trusts a confirmed contract term: a signed
// contract is close to the strongest evidence there is.
const SignalTrust = 0.95

// SignalType marks lead_signals rows that come from contracts.
const SignalType = "CONTRACT_TERM"

func trustBasis(t models.ContractTerm) string {
	switch {
	case t.Source == SourceUser:
		return "USER_ENTERED"
	case t.Review == ReviewEdited:
		return "USER_EDITED"
	}
	return "USER_CONFIRMED_AI"
}

// syncSignals keeps the contract's signals in step with its confirmed terms:
// one signal per confirmed term that has a category, updated in place, removed
// when the term is rejected. Contract facts do not decay while the contract is
// current, so each signal carries the end date as current_until.
func (s *Service) syncSignals(tx *gorm.DB, tenantID string, contractID uuid.UUID) error {
	c, err := s.loadContract(tx, tenantID, contractID)
	if err != nil {
		return err
	}
	terms, err := loadTerms(tx, tenantID, contractID)
	if err != nil {
		return err
	}
	var existing []models.LeadSignal
	if err := clean(tx).Where("tenant_id = ? AND contract_id = ?", tenantID, contractID).Find(&existing).Error; err != nil {
		return err
	}
	byItem := map[string]models.LeadSignal{}
	for _, e := range existing {
		byItem[e.ItemID] = e
	}
	keep := map[string]bool{}
	for _, t := range terms {
		spec, ok := Spec(t.Key)
		if !ok || spec.Category == "" {
			continue
		}
		v, confirmed, counts := Effective(t)
		if !confirmed || !counts {
			continue
		}
		item := t.ID.String()
		keep[item] = true
		var conf *float64
		if t.Source == SourceAI {
			cv := t.Confidence
			conf = &cv
		}
		confirmedAt := c.CreatedAt
		if t.ReviewedAt != nil {
			confirmedAt = *t.ReviewedAt
		}
		var by uuid.UUID
		if t.ReviewedBy != nil {
			by = *t.ReviewedBy
		}
		acc := c.AccountID
		cid := c.ID
		row := models.LeadSignal{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
			OriginKind:      models.SignalOriginContract, OriginID: cid,
			ContractID:      &cid, ItemID: item, SignalType: SignalType, Field: t.Key, Value: v,
			SourceType: "CONTRACT", SourceTrust: SignalTrust, TrustBasis: trustBasis(t), AIConfidence: conf,
			Origin: pageLabel(t.Page, t.Clause), LeadSource: c.Title, Category: spec.Category, CurrentUntil: c.EndDate,
			CapturedAt: c.CreatedAt, ConfirmedAt: confirmedAt, ConfirmedBy: by, AccountID: &acc,
		}
		if prev, ok := byItem[item]; ok {
			if err := clean(tx).Model(&models.LeadSignal{}).Where("id = ?", prev.ID).Updates(map[string]interface{}{
				"field": row.Field, "value": row.Value, "trust_basis": row.TrustBasis, "ai_confidence": row.AIConfidence,
				"origin": row.Origin, "lead_source": row.LeadSource, "category": row.Category, "current_until": row.CurrentUntil,
				"confirmed_at": row.ConfirmedAt, "confirmed_by": row.ConfirmedBy, "account_id": row.AccountID, "updated_at": time.Now(),
			}).Error; err != nil {
				return err
			}
			continue
		}
		if err := clean(tx).Create(&row).Error; err != nil {
			return err
		}
	}
	for _, e := range existing {
		if !keep[e.ItemID] {
			if err := clean(tx).Delete(&models.LeadSignal{}, "id = ?", e.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
