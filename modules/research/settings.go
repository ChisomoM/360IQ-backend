package research

import (
	"errors"
	"strings"

	"backend/models"
	"backend/modules/profiles"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// maxAboutRunes bounds the "About your business" text.
const maxAboutRunes = 2000

// Settings are an organisation's research settings as the API shows them.
type Settings struct {
	About   string `json:"about"`
	CanEdit bool   `json:"can_edit"`
}

// GetSettings returns the organisation's research settings.
func (s *Service) GetSettings(db *gorm.DB, actor profiles.Actor) (*Settings, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	out := &Settings{CanEdit: s.allowed(db, actor.UserID, PermSettings)}
	var row models.ResearchSettings
	err := clean(db).Where("tenant_id = ?", actor.TenantID).Take(&row).Error
	switch {
	case err == nil:
		out.About = row.About
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}
	return out, nil
}

// SaveSettings stores the "About your business" text. It needs
// system.settings. The text is given to the brief as data.
func (s *Service) SaveSettings(db *gorm.DB, actor profiles.Actor, about string) (*Settings, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	if !s.allowed(db, actor.UserID, PermSettings) {
		return nil, ErrForbidden
	}
	about = strings.TrimSpace(about)
	if err := checkText("about", about, maxAboutRunes, false); err != nil {
		return nil, invalidf("The text about your business %s.", strings.TrimPrefix(err.Error(), "about "))
	}
	uid := actor.UserID
	row := models.ResearchSettings{TenantID: actor.TenantID, About: about, UpdatedBy: &uid}
	if err := clean(db).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"about", "updated_by", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return nil, err
	}
	return s.GetSettings(db, actor)
}
