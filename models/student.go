package models

import (
	"time"

	"github.com/google/uuid"
)

// To be deleted
// Student represents an enrolled student in the university
type Student struct {
	BaseModel

	// Link to User account
	UserID uuid.UUID `json:"user_id" gorm:"type:uuid;uniqueIndex;not null"`
	User   User      `json:"user" gorm:"foreignKey:UserID"`

	// Link to Approved Application
	ApplicationID *uuid.UUID   `json:"application_id" gorm:"type:uuid;uniqueIndex"`
	Application   *Application `json:"application,omitempty" gorm:"foreignKey:ApplicationID"`

	// Student Identifiers
	StudentID string `json:"student_id" gorm:"type:varchar(255);uniqueIndex;not null"` // Registration Number (e.g., UNIDIS-2026-CS-00123)

	// Academic Status
	EnrollmentStatus string `json:"enrollment_status" gorm:"default:'active';index"` // active, suspended, graduated, withdrawn

	// Current Academic Info
	CurrentYear     int     `json:"current_year"`     // 1, 2, 3...
	CurrentSemester int     `json:"current_semester"` // 1, 2
	GPA             float64 `json:"gpa"`

	// Timestamps
	EnrollmentDate         time.Time  `json:"enrollment_date"`
	ExpectedGraduationDate *time.Time `json:"expected_graduation_date"`
}

func (Student) TableName() string {
	return "students"
}
