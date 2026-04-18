package services

import (
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type UserDepartmentService struct{}

func NewUserDepartmentService() *UserDepartmentService {
	return &UserDepartmentService{}
}

// AssignToDepartment assigns user to department
func (s *UserDepartmentService) AssignToDepartment(db *gorm.DB, userID uuid.UUID, deptID uuid.UUID) (*models.UserDepartment, error) {
	// Verify department exists
	var dept models.Department
	if err := db.First(&dept, deptID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("department not found")
		}
		return nil, err
	}

	// Verify user exists
	var user models.User
	if err := db.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}

	// Check if assignment already exists
	var existing models.UserDepartment
	err := db.Where("user_id = ? AND department_id = ?", userID, deptID).First(&existing).Error
	if err == nil {
		return nil, errors.New("user already assigned to this department")
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// Create new assignment
	assignment := models.UserDepartment{
		UserID:       userID,
		DepartmentID: deptID,
	}

	if err := db.Create(&assignment).Error; err != nil {
		return nil, err
	}

	return &assignment, nil
}

// GetUserDepartments fetches departments for user (preload full Department records)
func (s *UserDepartmentService) GetUserDepartments(db *gorm.DB, userID uuid.UUID) ([]models.Department, error) {
	var assignments []models.UserDepartment
	err := db.Preload("Department").Where("user_id = ?", userID).Find(&assignments).Error
	if err != nil {
		return nil, err
	}

	// Extract departments
	depts := make([]models.Department, len(assignments))
	for i, a := range assignments {
		depts[i] = a.Department
	}

	return depts, nil
}

// RemoveFromDepartment soft deletes assignment
func (s *UserDepartmentService) RemoveFromDepartment(db *gorm.DB, userID uuid.UUID, deptID uuid.UUID) error {
	return db.Where("user_id = ? AND department_id = ?", userID, deptID).Delete(&models.UserDepartment{}).Error
}

// RemoveAllDepartments clears all department assignments
func (s *UserDepartmentService) RemoveAllDepartments(db *gorm.DB, userID uuid.UUID) error {
	return db.Where("user_id = ?", userID).Delete(&models.UserDepartment{}).Error
}
