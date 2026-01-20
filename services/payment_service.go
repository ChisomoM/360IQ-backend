package services

import (
	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PaymentService struct{}

func NewPaymentService() *PaymentService {
	return &PaymentService{}
}

// CreatePayment records a new payment
func (s *PaymentService) CreatePayment(db *gorm.DB, payment *models.Payment) error {
	return db.Create(payment).Error
}

// ListPayments returns a list of payments with pagination
func (s *PaymentService) ListPayments(db *gorm.DB, limit int) ([]models.Payment, error) {
	var payments []models.Payment
	err := db.Preload("Member").Order("payment_date desc").Limit(limit).Find(&payments).Error
	return payments, err
}

// GetMemberPayments returns payments for a specific member
func (s *PaymentService) GetMemberPayments(db *gorm.DB, memberID uuid.UUID) ([]models.Payment, error) {
	var payments []models.Payment
	err := db.Where("member_id = ?", memberID).Order("payment_date desc").Find(&payments).Error
	return payments, err
}
