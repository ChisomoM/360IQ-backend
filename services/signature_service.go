package services

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type SignatureService struct {
	emailService *EmailService
}

func NewSignatureService(emailService *EmailService) *SignatureService {
	return &SignatureService{emailService: emailService}
}

// RequestSignature creates a new signature request and notifies the signer by email.
func (s *SignatureService) RequestSignature(db *gorm.DB, documentID, requesterID, signerID uuid.UUID, message string, expiresAt *time.Time, signOrder int) (*models.SignatureRequest, error) {
	// Validate the document exists
	var doc models.Document
	if err := db.First(&doc, "id = ?", documentID).Error; err != nil {
		return nil, errors.New("document not found")
	}

	// Validate the signer exists
	var signer models.User
	if err := db.First(&signer, "id = ?", signerID).Error; err != nil {
		return nil, errors.New("signer not found")
	}

	req := models.SignatureRequest{
		DocumentID:    documentID,
		SignerID:      signerID,
		RequestedByID: requesterID,
		Status:        models.SignatureStatusPending,
		Message:       message,
		ExpiresAt:     expiresAt,
		SignOrder:     signOrder,
	}

	if err := db.Create(&req).Error; err != nil {
		return nil, fmt.Errorf("creating signature request: %w", err)
	}

	// Non-blocking email notification
	go func() {
		subject := fmt.Sprintf("Signature requested: %s", doc.Title)
		body := fmt.Sprintf(
			"<p>Hello %s,</p><p>You have been asked to sign the document <strong>%s</strong>.</p>"+
				"<p>%s</p><p>Please log in to UNIDIMS to review and sign.</p>",
			signer.FirstName, doc.Title, message,
		)
		_ = s.emailService.SendHTMLEmail(signer.Email, subject, body)
	}()

	return &req, nil
}

// Sign records the signer's approval and computes a tamper-evident hash.
func (s *SignatureService) Sign(db *gorm.DB, requestID, signerID uuid.UUID) (*models.SignatureRequest, error) {
	var req models.SignatureRequest
	if err := db.Preload("Document").First(&req, "id = ?", requestID).Error; err != nil {
		return nil, errors.New("signature request not found")
	}

	if req.SignerID != signerID {
		return nil, errors.New("you are not the designated signer for this request")
	}
	if req.Status != models.SignatureStatusPending {
		return nil, fmt.Errorf("request is already %s", req.Status)
	}
	if req.ExpiresAt != nil && time.Now().After(*req.ExpiresAt) {
		_ = db.Model(&req).Update("status", models.SignatureStatusExpired)
		return nil, errors.New("signature request has expired")
	}

	now := time.Now()

	// Build deterministic proof string and hash it
	proofStr := fmt.Sprintf("%s|%s|%s", req.Document.FileHash, signerID.String(), strconv.FormatInt(now.Unix(), 10))
	hash := sha256.Sum256([]byte(proofStr))
	hexHash := fmt.Sprintf("%x", hash)

	if err := db.Model(&req).Updates(map[string]interface{}{
		"status":         models.SignatureStatusSigned,
		"signed_at":      now,
		"signature_hash": hexHash,
	}).Error; err != nil {
		return nil, fmt.Errorf("recording signature: %w", err)
	}

	req.Status = models.SignatureStatusSigned
	req.SignedAt = &now
	req.SignatureHash = hexHash
	return &req, nil
}

// Decline lets a signer reject a signature request with an optional note.
func (s *SignatureService) Decline(db *gorm.DB, requestID, signerID uuid.UUID, note string) (*models.SignatureRequest, error) {
	var req models.SignatureRequest
	if err := db.First(&req, "id = ?", requestID).Error; err != nil {
		return nil, errors.New("signature request not found")
	}
	if req.SignerID != signerID {
		return nil, errors.New("you are not the designated signer for this request")
	}
	if req.Status != models.SignatureStatusPending {
		return nil, fmt.Errorf("request is already %s", req.Status)
	}

	now := time.Now()
	if err := db.Model(&req).Updates(map[string]interface{}{
		"status":       models.SignatureStatusDeclined,
		"declined_at":  now,
		"decline_note": note,
	}).Error; err != nil {
		return nil, fmt.Errorf("declining signature request: %w", err)
	}

	req.Status = models.SignatureStatusDeclined
	req.DeclinedAt = &now
	req.DeclineNote = note
	return &req, nil
}

// GetRequestsForSigner returns all pending signature requests assigned to a user.
func (s *SignatureService) GetRequestsForSigner(db *gorm.DB, signerID uuid.UUID) ([]models.SignatureRequest, error) {
	var reqs []models.SignatureRequest
	err := db.
		Preload("Document").
		Preload("RequestedBy").
		Where("signer_id = ?", signerID).
		Order("sign_order asc, created_at asc").
		Find(&reqs).Error
	return reqs, err
}

// GetRequestsForDocument returns all signature requests on a given document.
func (s *SignatureService) GetRequestsForDocument(db *gorm.DB, documentID uuid.UUID) ([]models.SignatureRequest, error) {
	var reqs []models.SignatureRequest
	err := db.
		Preload("Signer").
		Preload("RequestedBy").
		Where("document_id = ?", documentID).
		Order("sign_order asc, created_at asc").
		Find(&reqs).Error
	return reqs, err
}
