package models

import (
	"github.com/google/uuid"
)

// Referral represents a referral between a referrer and a referee
type Referral struct {
	BaseModel
	ReferrerID    uuid.UUID  `json:"referrer_id" gorm:"type:uuid;not null;index"`
	Referrer      User       `json:"referrer" gorm:"foreignKey:ReferrerID"`
	RefereeID     *uuid.UUID `json:"referee_id" gorm:"type:uuid;index"`
	Referee       *User      `json:"referee" gorm:"foreignKey:RefereeID"`
	ReferredEmail string     `json:"referred_email" gorm:"not null"`
	Status        string     `json:"status" gorm:"default:'pending'"` // pending, eligible, requested, paid
	Amount        float64    `json:"amount" gorm:"default:0"`
}
