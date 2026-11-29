package proposals

import (
	"strings"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Subject kinds whose name can be shown.
const (
	SubjectAccount = "ACCOUNT"
	SubjectContact = "CONTACT"
)

// nameSubjects fills SubjectName for company and person subjects, only for a
// viewer who may see profiles. A name that cannot be read stays empty.
func (s *Service) nameSubjects(db *gorm.DB, actor profiles.Actor, views []View) {
	var accounts, contacts []uuid.UUID
	for _, v := range views {
		if v.SubjectID == nil {
			continue
		}
		switch v.SubjectKind {
		case SubjectAccount:
			accounts = append(accounts, *v.SubjectID)
		case SubjectContact:
			contacts = append(contacts, *v.SubjectID)
		}
	}
	if len(accounts) == 0 && len(contacts) == 0 {
		return
	}
	if ok, err := s.allowed(db, actor, profiles.PermView); err != nil || !ok {
		return
	}
	names := map[uuid.UUID]string{}
	if len(accounts) > 0 {
		var rows []models.Account
		if clean(db).Select("id", "name").Where("tenant_id = ? AND id IN ?", actor.TenantID, accounts).Find(&rows).Error == nil {
			for _, a := range rows {
				names[a.ID] = a.Name
			}
		}
	}
	if len(contacts) > 0 {
		var rows []models.Contact
		if clean(db).Select("id", "first_name", "last_name").Where("tenant_id = ? AND id IN ?", actor.TenantID, contacts).Find(&rows).Error == nil {
			for _, p := range rows {
				names[p.ID] = strings.TrimSpace(p.FirstName + " " + p.LastName)
			}
		}
	}
	for i := range views {
		if views[i].SubjectID != nil {
			views[i].SubjectName = names[*views[i].SubjectID]
		}
	}
}
