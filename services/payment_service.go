package services

import (
	"backend/models"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PaymentService struct{}

func NewPaymentService() *PaymentService {
	return &PaymentService{}
}

// CreatePayment records a new payment
func (s *PaymentService) CreatePayment(db *gorm.DB, req *models.Payment) (*models.Payment, error) {
	req.Status = models.PaymentStatusPending
	req.PaymentDate = time.Now()

	if err := db.Create(req).Error; err != nil {
		return nil, err
	}
	return req, nil
}

// VerifyPayment marks a payment as verified
func (s *PaymentService) VerifyPayment(db *gorm.DB, id uuid.UUID, verifiedBy uuid.UUID) (*models.Payment, error) {
	var payment models.Payment
	if err := db.First(&payment, id).Error; err != nil {
		return nil, err
	}

	if payment.Status == models.PaymentStatusVerified {
		return nil, errors.New("payment already verified")
	}

	payment.Status = models.PaymentStatusVerified
	payment.VerifiedByID = &verifiedBy
	now := time.Now()
	payment.VerifiedAt = &now

	if err := db.Save(&payment).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// RejectPayment marks a payment as rejected
func (s *PaymentService) RejectPayment(db *gorm.DB, id uuid.UUID, reason string, verifiedBy uuid.UUID) (*models.Payment, error) {
	var payment models.Payment
	if err := db.First(&payment, id).Error; err != nil {
		return nil, err
	}

	payment.Status = models.PaymentStatusRejected
	payment.RejectionReason = reason
	payment.VerifiedByID = &verifiedBy
	now := time.Now()
	payment.VerifiedAt = &now

	if err := db.Save(&payment).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// ListPayments retrieves payments with optional filtering
func (s *PaymentService) ListPayments(db *gorm.DB, status string, studentID string) ([]models.Payment, error) {
	var payments []models.Payment
	query := db.Model(&models.Payment{}).Preload("User").Preload("Student").Preload("ProofDocument")

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if studentID != "" {
		query = query.Where("student_id = ?", studentID)
	}

	if err := query.Order("payment_date desc").Find(&payments).Error; err != nil {
		return nil, err
	}
	return payments, nil
}

// GetPayment retrieves a single payment
func (s *PaymentService) GetPayment(db *gorm.DB, id uuid.UUID) (*models.Payment, error) {
	var payment models.Payment
	if err := db.Preload("User").Preload("Student").Preload("ProofDocument").First(&payment, id).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// GetRevenueStats calculates revenue statistics
func (s *PaymentService) GetRevenueStats(db *gorm.DB, startDate, endDate time.Time) (map[string]float64, error) {
	stats := make(map[string]float64)

	// Total Revenue (Verified)
	var total float64
	db.Model(&models.Payment{}).
		Where("status = ? AND payment_date BETWEEN ? AND ?", models.PaymentStatusVerified, startDate, endDate).
		Select("SUM(amount)").
		Scan(&total)
	stats["total_revenue"] = total

	// Count by Status
	var pendingCount int64
	db.Model(&models.Payment{}).Where("status = ?", models.PaymentStatusPending).Count(&pendingCount)
	stats["pending_count"] = float64(pendingCount)

	return stats, nil
}
