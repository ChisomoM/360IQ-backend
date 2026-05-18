package dashboard

import (
	"backend/models"
	"backend/services"

	"gorm.io/gorm"
)

// Service wraps the dashboard business logic
type Service struct {
	legacyService *services.DashboardService
}

// NewService creates a new dashboard service
func NewService(legacyService *services.DashboardService) *Service {
	return &Service{legacyService: legacyService}
}

// GetVisibleCards returns dashboard cards visible to the user
func (s *Service) GetVisibleCards(db *gorm.DB, user *models.User, tenantID string) (interface{}, error) {
	return s.legacyService.GetVisibleCards(db, user, tenantID)
}

// GetEscalations returns escalated items
func (s *Service) GetEscalations(db *gorm.DB, tenantID string, thresholdDays int) (interface{}, error) {
	return s.legacyService.GetEscalations(db, tenantID, thresholdDays)
}

// UpdateCardDefinition updates a card definition
func (s *Service) UpdateCardDefinition(db *gorm.DB, tenantID, cardID string, req models.UpdateCardDefinitionRequest) (interface{}, error) {
	return s.legacyService.UpdateCardDefinition(db, tenantID, cardID, req)
}

// GetAllCardDefinitions returns all card definitions
func (s *Service) GetAllCardDefinitions(db *gorm.DB, tenantID string) (interface{}, error) {
	return s.legacyService.GetAllCardDefinitions(db, tenantID)
}

// CreateCardDefinition creates a new card definition
func (s *Service) CreateCardDefinition(db *gorm.DB, tenantID string, req models.CreateCardDefinitionRequest) (interface{}, error) {
	return s.legacyService.CreateCardDefinition(db, tenantID, req)
}

// GetCardsGroupedByZone returns cards grouped by layout zone
func (s *Service) GetCardsGroupedByZone(db *gorm.DB, user *models.User, tenantID string) (interface{}, error) {
	return s.legacyService.GetVisibleCardsGroupedByZone(db, user, tenantID)
}
