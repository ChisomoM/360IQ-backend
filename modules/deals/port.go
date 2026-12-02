package deals

import (
	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Access answers what other modules need to know about deals (ContractIQ's deal
// picker and links, CaptureIQ's won-deal signals) through interfaces they
// declare themselves. main wires it in, so those modules do not depend on this
// one and stay usable without it.
type Access struct{}

// Lookup returns what the person may know about the deal. found is false when no
// such deal exists in the tenant (a deleted deal is still found, so a contract
// can keep showing its reference). Visible follows deal scope; ValueVisible
// follows deals.view_value.
func (Access) Lookup(db *gorm.DB, pa profiles.Actor, id uuid.UUID) (models.DealAccess, bool) {
	var d models.Deal
	if clean(db).Unscoped().Select("id", "reference", "title", "account_id").
		Where("tenant_id = ? AND id = ?", pa.TenantID, id).First(&d).Error != nil {
		return models.DealAccess{}, false
	}
	out := models.DealAccess{ID: d.ID, Reference: d.Reference}
	if pa.User == nil {
		return out, true
	}
	a := ActorFor(db, pa)
	if _, err := Load(db, a, id); err != nil {
		return out, true
	}
	out.Visible, out.Title, out.AccountID, out.ValueVisible = true, d.Title, d.AccountID, a.ViewValue
	return out, true
}
