package profiles

import (
	"fmt"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DuplicateView is one queued possible duplicate, with names for the reviewer.
type DuplicateView struct {
	ID         uuid.UUID `json:"id"`
	EntityType string    `json:"entity_type"`
	RecordID   uuid.UUID `json:"record_id"`
	RecordName string    `json:"record_name"`
	OtherID    uuid.UUID `json:"other_id"`
	OtherName  string    `json:"other_name"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// queueDetailDuplicates is called after a viewer who may not see contact details created a record. Matching
// on contact details is hidden from that viewer, so the match is recorded for people who can see them.
// The creator's answer is identical whether or not anything is queued.
func queueDetailDuplicates(tx *gorm.DB, actor Actor, entity string, id uuid.UUID, person PersonMatchInput, company CompanyMatchInput) error {
	if !actor.Masked() {
		return nil
	}
	var match *MatchResult
	var err error
	if entity == EntityPerson {
		person.Masked, person.ExcludeID = false, &id
		match, err = MatchPerson(tx, actor.TenantID, person)
	} else {
		company.Masked, company.ExcludeID = false, &id
		match, err = MatchCompany(tx, actor.TenantID, company)
	}
	if err != nil {
		return err
	}
	for _, c := range match.Candidates {
		reason := ""
		for _, r := range c.Reasons {
			switch r {
			case ReasonEmail, ReasonPhone, ReasonDomain, ReasonPhoneOtherName:
				reason = r
			}
		}
		if reason == "" {
			continue
		}
		row := models.PossibleDuplicate{
			TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
			EntityType:      entity, RecordID: id, OtherID: c.ID, Reason: reason, Status: "OPEN", CreatedBy: actor.UserID,
		}
		if err := clean(tx).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// ListPossibleDuplicates returns the open queue. Only people who may see contact details can read it.
func ListPossibleDuplicates(db *gorm.DB, actor Actor) ([]DuplicateView, error) {
	if actor.Masked() {
		return nil, fmt.Errorf("%w: not allowed", ErrInvalid)
	}
	var rows []models.PossibleDuplicate
	if err := clean(db).Where("tenant_id = ? AND status = ?", actor.TenantID, "OPEN").Order("created_at DESC").Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]DuplicateView, 0, len(rows))
	for _, r := range rows {
		v := DuplicateView{ID: r.ID, EntityType: r.EntityType, RecordID: r.RecordID, OtherID: r.OtherID, Reason: r.Reason, CreatedAt: r.CreatedAt}
		if r.EntityType == EntityPerson {
			var a, b models.Contact
			clean(db).Where("id = ?", r.RecordID).First(&a)
			clean(db).Where("id = ?", r.OtherID).First(&b)
			v.RecordName, v.OtherName = fullName(a.FirstName, a.LastName), fullName(b.FirstName, b.LastName)
		} else {
			var a, b models.Account
			clean(db).Where("id = ?", r.RecordID).First(&a)
			clean(db).Where("id = ?", r.OtherID).First(&b)
			v.RecordName, v.OtherName = a.Name, b.Name
		}
		out = append(out, v)
	}
	return out, nil
}

// ResolvePossibleDuplicate dismisses a queued pair, or merges it: survivorID (one of the two) survives.
func ResolvePossibleDuplicate(db *gorm.DB, actor Actor, id uuid.UUID, action string, survivorID *uuid.UUID) error {
	if actor.Masked() {
		return fmt.Errorf("%w: not allowed", ErrInvalid)
	}
	var row models.PossibleDuplicate
	if err := clean(db).Where("tenant_id = ? AND id = ? AND status = ?", actor.TenantID, id, "OPEN").First(&row).Error; err != nil {
		return ErrNotFound
	}
	resolution := "DISMISSED"
	switch action {
	case "dismiss":
	case "merge":
		if survivorID == nil || (*survivorID != row.RecordID && *survivorID != row.OtherID) {
			return invalid("choose which of the two records to keep")
		}
		merged := row.RecordID
		if *survivorID == row.RecordID {
			merged = row.OtherID
		}
		var err error
		if row.EntityType == EntityPerson {
			_, err = MergePeople(db, actor, *survivorID, merged)
		} else {
			_, err = MergeCompanies(db, actor, *survivorID, merged)
		}
		if err != nil {
			return err
		}
		resolution = "MERGED"
	default:
		return invalid("unknown action")
	}
	now := time.Now()
	u := actor.UserID
	return clean(db).Model(&row).Updates(map[string]interface{}{"status": "RESOLVED", "resolution": resolution, "resolved_by": &u, "resolved_at": now}).Error
}
