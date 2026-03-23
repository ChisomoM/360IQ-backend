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

// RequestParams holds all inputs for creating a signature request.
type RequestParams struct {
	Message       string
	ExpiresAt     *time.Time
	SignOrder     int
	SignaturePage int
	SignatureX    float64
	SignatureY    float64
	SignatureW    float64
	SignatureH    float64
}

// RequestSignature creates a new signature request and notifies the signer by email.
func (s *SignatureService) RequestSignature(db *gorm.DB, documentID, requesterID, signerID uuid.UUID, params RequestParams) (*models.SignatureRequest, error) {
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

	signOrder := params.SignOrder
	if signOrder < 1 {
		signOrder = 1
	}
	page := params.SignaturePage
	if page < 1 {
		page = 1
	}

	req := models.SignatureRequest{
		DocumentID:    documentID,
		SignerID:      signerID,
		RequestedByID: requesterID,
		Status:        models.SignatureStatusPending,
		Message:       params.Message,
		ExpiresAt:     params.ExpiresAt,
		SignOrder:     signOrder,
		SignaturePage: page,
		SignatureX:    params.SignatureX,
		SignatureY:    params.SignatureY,
		SignatureW:    params.SignatureW,
		SignatureH:    params.SignatureH,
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
			signer.FirstName, doc.Title, params.Message,
		)
		_ = s.emailService.SendHTMLEmail(signer.Email, subject, body)
	}()

	return &req, nil
}

// SignParams carries the ID of the signed PDF version uploaded by the client.
type SignParams struct {
	SignedVersionID *uuid.UUID
}

// Sign records the signer's approval and computes a tamper-evident hash.
func (s *SignatureService) Sign(db *gorm.DB, requestID, signerID uuid.UUID, params SignParams) (*models.SignatureRequest, error) {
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

	// Position fields (page, x, y, w, h) were set by the requester at request-creation time.
	// The signer only provides the ID of the uploaded signed PDF version.
	updates := map[string]interface{}{
		"status":         models.SignatureStatusSigned,
		"signed_at":      now,
		"signature_hash": hexHash,
	}
	if params.SignedVersionID != nil {
		updates["signed_version_id"] = params.SignedVersionID
	}

	if err := db.Model(&req).Updates(updates).Error; err != nil {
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
