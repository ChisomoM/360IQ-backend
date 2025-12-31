package models

import (
	"time"

	"gorm.io/gorm"
)

// Tenant represents a tenant in the meta database
type Tenant struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	Name      string         `json:"name" gorm:"uniqueIndex;not null"`
	DBName    string         `json:"db_name" gorm:"uniqueIndex;not null"`
	Status    string         `json:"status" gorm:"index;default:'active'"` // active, inactive
	Config    string         `json:"config" gorm:"type:jsonb"`       // JSON config for tenant
	Features  string         `json:"features" gorm:"type:jsonb"`     // JSON features flags
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`
}

// SuperAdmin represents a super admin user
type SuperAdmin struct {
	ID           uint           `json:"id" gorm:"primaryKey"`
	Email        string         `json:"email" gorm:"unique;not null"`
	PasswordHash string         `json:"-" gorm:"not null"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	DeletedAt    gorm.DeletedAt `json:"-" gorm:"index"`
}