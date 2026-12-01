package deals

import (
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The tag a won deal's signals carry for ValueIQ. Proposed in docs/DEALS_API.md
// and to be confirmed with the ValueIQ owner: change it here only.
const (
	SignalType     = "DEAL_WON"
	SignalCategory = "FINANCIAL"
	SignalSource   = "DEAL"
	// SignalTrust: a person recorded the win. A signed contract term is 0.95.
	SignalTrust = 0.9
)

// Item ids of a won deal's signals.
const (
	itemWonValue = "won_value"
	itemWonDate  = "won_date"
)

// syncSignals keeps a deal's signals in step with the deal: while it is Won it
// has a value signal (when it has a value) and a date signal; otherwise none.
// It runs in the transaction of every change that can affect them.
func syncSignals(tx *gorm.DB, d *models.Deal, stage *models.DealStage, mainID *uuid.UUID, by uuid.UUID) error {
	var existing []models.LeadSignal
	if err := clean(tx).Where("tenant_id = ? AND origin_kind = ? AND origin_id = ?", d.TenantID, models.SignalOriginDeal, d.ID).Find(&existing).Error; err != nil {
		return err
	}
	byItem := map[string]models.LeadSignal{}
	for _, e := range existing {
		byItem[e.ItemID] = e
	}
	want := map[string]models.LeadSignal{}
	if stage.Kind == KindWon {
		closed := d.StageEnteredAt
		if d.CloseDate != nil {
			closed = *d.CloseDate
		}
		acc := d.AccountID
		base := models.LeadSignal{
			TenantBaseModel: models.TenantBaseModel{TenantID: d.TenantID},
			OriginKind:      models.SignalOriginDeal, OriginID: d.ID, SignalType: SignalType, Category: SignalCategory,
			SourceType: SignalSource, SourceTrust: SignalTrust, TrustBasis: "USER_ENTERED", Origin: "Deal won",
			LeadSource: d.Reference, CapturedAt: closed, ConfirmedAt: d.StageEnteredAt, ConfirmedBy: by, AccountID: &acc, ContactID: mainID,
		}
		if d.AmountMinor != nil && *d.AmountMinor > 0 {
			s := base
			s.ItemID, s.Field, s.Value = itemWonValue, "deal_value", SignalValue(d.Currency, *d.AmountMinor)
			want[itemWonValue] = s
		}
		s := base
		s.ItemID, s.Field, s.Value = itemWonDate, "deal_won_date", closed.Format("2006-01-02")
		want[itemWonDate] = s
	}
	for item, s := range want {
		if prev, ok := byItem[item]; ok {
			if prev.Value == s.Value && sameID(prev.ContactID, s.ContactID) && prev.AccountID != nil && *prev.AccountID == d.AccountID && prev.LeadSource == s.LeadSource {
				continue
			}
			if err := clean(tx).Model(&models.LeadSignal{}).Where("id = ?", prev.ID).Updates(map[string]interface{}{
				"value": s.Value, "captured_at": s.CapturedAt, "confirmed_at": s.ConfirmedAt, "confirmed_by": by,
				"contact_id": s.ContactID, "account_id": s.AccountID, "lead_source": s.LeadSource, "updated_at": time.Now().UTC(),
			}).Error; err != nil {
				return err
			}
			continue
		}
		row := s
		if err := clean(tx).Create(&row).Error; err != nil {
			return err
		}
	}
	for item, e := range byItem {
		if _, keep := want[item]; !keep {
			// a deal that leaves Won, or loses its value, takes its signal back
			if err := clean(tx).Unscoped().Delete(&models.LeadSignal{}, "id = ?", e.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
