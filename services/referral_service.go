package services

import (
	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ReferralService struct {
}

func NewReferralService() *ReferralService {
	return &ReferralService{}
}

// GetUserReferrals returns a list of referrals made by a user
func (s *ReferralService) GetUserReferrals(db *gorm.DB, userID uuid.UUID) ([]models.Referral, error) {
	var referrals []models.Referral
	if err := db.Where("referrer_id = ?", userID).Find(&referrals).Error; err != nil {
		return nil, err
	}
	return referrals, nil
}

// ListAll returns all referrals (Admin only)
func (s *ReferralService) ListAll(db *gorm.DB) ([]models.Referral, error) {
	var referrals []models.Referral
	if err := db.Preload("Referrer").Preload("Referee").Order("created_at desc").Find(&referrals).Error; err != nil {
		return nil, err
	}
	return referrals, nil
}

// UpdateStatus updates the status of a referral
func (s *ReferralService) UpdateStatus(db *gorm.DB, id uuid.UUID, status string) error {
	return db.Model(&models.Referral{}).Where("id = ?", id).Update("status", status).Error
}

// RequestPayout updates a referral status to 'requested' (Teacher action)
func (s *ReferralService) RequestPayout(db *gorm.DB, id uuid.UUID, userID uuid.UUID) error {
	return db.Model(&models.Referral{}).
		Where("id = ? AND referrer_id = ? AND status = ?", id, userID, "eligible").
		Update("status", "requested").Error
}

// GetReferralStats returns referral statistics for a user
func (s *ReferralService) GetReferralStats(db *gorm.DB, userID uuid.UUID) (map[string]interface{}, error) {
	var totalReferrals int64
	var paidReferrals int64
	var eligibleReferrals int64
	var pendingReferrals int64
	var paidAmount float64

	db.Model(&models.Referral{}).Where("referrer_id = ?", userID).Count(&totalReferrals)
	db.Model(&models.Referral{}).Where("referrer_id = ? AND status = ?", userID, "paid").Count(&paidReferrals)
	db.Model(&models.Referral{}).Where("referrer_id = ? AND status = ?", userID, "eligible").Count(&eligibleReferrals)
	db.Model(&models.Referral{}).Where("referrer_id = ? AND status = ?", userID, "pending").Count(&pendingReferrals)

	db.Model(&models.Referral{}).Where("referrer_id = ? AND status = ?", userID, "paid").Select("sum(amount)").Scan(&paidAmount)

	return map[string]interface{}{
		"total":       totalReferrals,
		"pending":     pendingReferrals,
		"paid":        paidReferrals,
		"eligible":    eligibleReferrals,
		"paid_amount": paidAmount,
	}, nil
}
