package services

import (
	"backend/models"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DepartmentService struct {
}

func NewDepartmentService() *DepartmentService {
	return &DepartmentService{}
}

// CreateDepartment creates a new department record
func (s *DepartmentService) CreateDepartment(db *gorm.DB, dept *models.Department) error {
	if dept.Name == "" {
		return errors.New("department name is required")
	}
	if dept.Code == "" {
		return errors.New("department code is required")
	}

	// Check for unique code within the same tenant
	var count int64
	db.Model(&models.Department{}).Where("tenant_id = ? AND code = ?", dept.TenantID, dept.Code).Count(&count)
	if count > 0 {
		return fmt.Errorf("department with code %s already exists in this tenant", dept.Code)
	}

	return db.Create(dept).Error
}

// GetDepartment retrieves a department by ID
func (s *DepartmentService) GetDepartment(db *gorm.DB, id uuid.UUID, preload []string) (*models.Department, error) {
	var dept models.Department
	query := db.Model(&models.Department{})

	for _, p := range preload {
		query = query.Preload(p)
	}

	if err := query.First(&dept, id).Error; err != nil {
		return nil, err
	}
	return &dept, nil
}

// ListDepartments returns departments in a tenant
func (s *DepartmentService) ListDepartments(db *gorm.DB, tenantID string) ([]models.Department, error) {
	var depts []models.Department
	if err := db.Where("tenant_id = ?", tenantID).Order("name asc").Preload("HeadOfDept").Find(&depts).Error; err != nil {
		return nil, err
	}
	return depts, nil
}

// UpdateDepartment updates department details
func (s *DepartmentService) UpdateDepartment(db *gorm.DB, id uuid.UUID, updates map[string]interface{}) error {
	return db.Model(&models.Department{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteDepartment removes a department
func (s *DepartmentService) DeleteDepartment(db *gorm.DB, id uuid.UUID) error {
	return db.Delete(&models.Department{}, id).Error
}
