package services

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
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
	TenantID      string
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

	// Enforce: signatures can only be requested on live documents
	// "active"   = default state (no workflow required)
	// "approved" = passed through a workflow approval step
	allowedStatuses := map[string]bool{"active": true, "approved": true}
	if !allowedStatuses[doc.Status] {
		return nil, fmt.Errorf("signatures can only be requested on active or approved documents (current status: %s)", doc.Status)
	}

	// Validate the signer exists
	var signer models.User
	if err := db.First(&signer, "id = ?", signerID).Error; err != nil {
		log.Printf("[SignatureService] signer not found: signerID=%s err=%v", signerID, err)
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
		TenantBaseModel: models.TenantBaseModel{TenantID: params.TenantID},
		DocumentID:      documentID,
		SignerID:         signerID,
		RequestedByID:   requesterID,
		Status:          models.SignatureStatusPending,
		Message:         params.Message,
		ExpiresAt:       params.ExpiresAt,
		SignOrder:       signOrder,
		SignaturePage:   page,
		SignatureX:      params.SignatureX,
		SignatureY:      params.SignatureY,
		SignatureW:      params.SignatureW,
		SignatureH:      params.SignatureH,
	}

	if err := db.Create(&req).Error; err != nil {
		return nil, fmt.Errorf("creating signature request: %w", err)
	}

	// Populate signer on the returned struct (already fetched above) so callers
	// can render the signer's name without a second query.
	req.Signer = &signer

	// Non-blocking email notification
	go func() {
		subject := fmt.Sprintf("Signature requested: %s", doc.Title)
		msgPart := ""
		if params.Message != "" {
			msgPart = fmt.Sprintf("<p><em>Message from requester:</em> %s</p>", params.Message)
		}
		body := fmt.Sprintf(
			"<p>Hello %s,</p><p>You have been asked to sign the document <strong>%s</strong>.</p>"+
				"%s<p>Please log in to UNIDIMS to review and sign.</p>",
			signer.FirstName, doc.Title, msgPart,
		)
		if err := s.emailService.SendHTMLEmail(signer.Email, subject, body); err != nil {
			log.Printf("[SignatureService] failed to send email to %s: %v", signer.Email, err)
		}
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

	// Enforce sign_order: all previous signers must have already signed
	if req.SignOrder > 1 {
		var pendingPrior int64
		if err := db.Model(&models.SignatureRequest{}).
			Where("document_id = ? AND sign_order < ? AND status != ?", req.DocumentID, req.SignOrder, models.SignatureStatusSigned).
			Count(&pendingPrior).Error; err != nil {
			return nil, errors.New("failed to check signing order")
		}
		if pendingPrior > 0 {
			return nil, errors.New("cannot sign out of order - previous signers must sign first")
		}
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

	// Check if all signatures for this document are now signed
	var pendingCount int64
	if err := db.Model(&models.SignatureRequest{}).
		Where("document_id = ? AND status = ?", req.DocumentID, models.SignatureStatusPending).
		Count(&pendingCount).Error; err == nil && pendingCount == 0 {
		// All signatures complete - update document status to "signed"
		_ = db.Model(&models.Document{}).Where("id = ?", req.DocumentID).Update("status", "signed")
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
	err := db.Model(&models.SignatureRequest{}).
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
	err := db.Model(&models.SignatureRequest{}).
		Preload("Signer").
		Preload("RequestedBy").
		Where("document_id = ?", documentID).
		Order("sign_order asc, created_at asc").
		Find(&reqs).Error
	return reqs, err
}

// AutoExpireRequests marks expired signature requests as expired if their expiry date has passed.
// This should be called periodically by a background job or cron task.
func (s *SignatureService) AutoExpireRequests(db *gorm.DB) error {
	now := time.Now()
	return db.Model(&models.SignatureRequest{}).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at < ?", models.SignatureStatusPending, now).
		Update("status", models.SignatureStatusExpired).Error
}
