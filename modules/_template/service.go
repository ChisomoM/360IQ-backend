package MODULENAME

import (
	"backend/global"

	"gorm.io/gorm"
)

// service is the unexported implementation of Service.
// It holds a reference to the shared app infrastructure (email, upload, config, logger).
// It does NOT hold a db reference; all methods receive db as a parameter.
type service struct {
	app *global.App
}

// Create creates a new entity
func (s *service) Create(db *gorm.DB, req CreateRequest) (*EntityDTO, error) {
	// Example: create a new domain model
	entity := &domainModel{
		ID:   "generated-id", // In practice, use UUID
		Name: req.Name,
	}

	// Persist to database (db is scoped by TenantMiddleware with WHERE tenant_id = ?)
	if err := db.Create(entity).Error; err != nil {
		s.app.Logger.Errorw("failed to create entity", "error", err)
		return nil, err
	}

	return &EntityDTO{
		ID:   entity.ID,
		Name: entity.Name,
	}, nil
}

// Get retrieves an entity by ID
func (s *service) Get(db *gorm.DB, id string) (*EntityDTO, error) {
	entity := &domainModel{}
	if err := db.First(entity, "id = ?", id).Error; err != nil {
		s.app.Logger.Warnw("entity not found", "id", id)
		return nil, err
	}
	return &EntityDTO{
		ID:   entity.ID,
		Name: entity.Name,
	}, nil
}

// List retrieves all entities for the current tenant
func (s *service) List(db *gorm.DB) ([]*EntityDTO, error) {
	var entities []*domainModel
	if err := db.Find(&entities).Error; err != nil {
		s.app.Logger.Errorw("failed to list entities", "error", err)
		return nil, err
	}

	results := make([]*EntityDTO, len(entities))
	for i, e := range entities {
		results[i] = &EntityDTO{ID: e.ID, Name: e.Name}
	}
	return results, nil
}

// Update updates an entity
func (s *service) Update(db *gorm.DB, id string, req CreateRequest) (*EntityDTO, error) {
	entity := &domainModel{}
	if err := db.First(entity, "id = ?", id).Error; err != nil {
		return nil, err
	}
	entity.Name = req.Name
	if err := db.Save(entity).Error; err != nil {
		s.app.Logger.Errorw("failed to update entity", "error", err)
		return nil, err
	}
	return &EntityDTO{ID: entity.ID, Name: entity.Name}, nil
}

// Delete deletes an entity
func (s *service) Delete(db *gorm.DB, id string) error {
	return db.Delete(&domainModel{}, "id = ?", id).Error
}
