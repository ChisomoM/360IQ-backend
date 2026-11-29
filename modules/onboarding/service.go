package onboarding

import (
	"backend/db"
	"backend/global"
	"backend/models"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/mail"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type service struct {
	app *global.App
}

// Compile-time interface check
var _ Service = (*service)(nil)

// editableStates are onboarding states where a company may edit details or upload documents.
var editableStates = map[string]bool{
	"REGISTERED":     true,
	"SUBMITTED":      true,
	"INFO_REQUESTED": true,
	"REJECTED":       true,
}

// docSuperseded marks a rejected document that the company has replaced with a new file.
const docSuperseded = "SUPERSEDED"

// allowedDocTypes defines the whitelisted document types for B2B CRM onboarding.
var allowedDocTypes = map[string]bool{
	"certificate_of_incorporation": true,
	"tax_clearance_certificate":    true,
	"data_protection_policy":       true,
	"standard_nda":                 true,
	"standard_contract_template":   true,
	"company_profile":              true,
	"other":                        true,
}

// validateTransition enforces the finite state machine contract for onboarding requests.
func validateTransition(from, to string) error {
	if from == to {
		return nil
	}

	valid := false
	switch from {
	case "REGISTERED":
		valid = (to == "SUBMITTED" || to == "DEACTIVATED")
	case "SUBMITTED":
		valid = (to == "UNDER_REVIEW" || to == "INFO_REQUESTED" || to == "APPROVED" || to == "REJECTED")
	case "UNDER_REVIEW":
		valid = (to == "APPROVED" || to == "REJECTED" || to == "INFO_REQUESTED")
	case "INFO_REQUESTED":
		valid = (to == "SUBMITTED")
	case "APPROVED":
		valid = (to == "ACTIVE")
	case "REJECTED":
		valid = (to == "SUBMITTED") // Allow re-submission
	case "ACTIVE":
		valid = (to == "SUSPENDED" || to == "DEACTIVATED")
	case "SUSPENDED":
		valid = (to == "ACTIVE" || to == "DEACTIVATED")
	case "DEACTIVATED":
		valid = false // terminal state
	}

	if !valid {
		return fmt.Errorf("invalid onboarding state transition from %s to %s", from, to)
	}
	return nil
}

// frontendBaseURL returns the configured frontend URL for generating claim/setup links.
func (s *service) frontendBaseURL() string {
	url := os.Getenv("FRONTEND_URL")
	if url == "" {
		return "http://localhost:5173" // Default fallback
	}
	return strings.TrimSuffix(url, "/")
}

// toOnboardingResponse translates database models to API response DTOs.
func toOnboardingResponse(db *gorm.DB, req models.OnboardingRequest, docs []models.OnboardingDocument, includeAdminNotes, includeInvitationMeta, includeTimeline bool, frontendURL string) *OnboardingResponse {
	var verticals []string
	if req.IndustryVerticals != "" {
		_ = json.Unmarshal([]byte(req.IndustryVerticals), &verticals)
	}

	var integrations []string
	if req.IntegrationsConfig != "" {
		_ = json.Unmarshal([]byte(req.IntegrationsConfig), &integrations)
	}

	docDTOs := make([]DocumentDTO, 0, len(docs))
	for _, d := range docs {
		docDTOs = append(docDTOs, DocumentDTO{
			ID:                 d.ID.String(),
			TenantID:           d.TenantID,
			DocumentType:       d.DocumentType,
			FilePath:           d.FilePath,
			FileSize:           d.FileSize,
			VerificationStatus: d.VerificationStatus,
			RejectionReason:    d.RejectionReason,
			CreatedAt:          d.CreatedAt.Format(time.RFC3339),
		})
	}

	resp := &OnboardingResponse{
		ID:                 req.ID.String(),
		TenantID:           req.TenantID,
		CompanyName:        req.CompanyName,
		CompanyType:        req.CompanyType,
		RegistrationNumber: req.RegistrationNumber,
		TaxNumber:          req.TaxNumber,
		Location:           req.Location,
		District:           req.District,
		Province:           req.Province,
		ContactEmail:       req.ContactEmail,
		ContactPhone:       req.ContactPhone,
		CommercialLead:     req.CommercialLead,
		IndustryVerticals:  verticals,
		ExpectedPipeline:   req.ExpectedPipeline,
		SalesTeamSize:      req.SalesTeamSize,
		IntegrationsConfig: integrations,
		State:              req.State,
		Documents:          docDTOs,
		CreatedAt:          req.CreatedAt.Format(time.RFC3339),
	}

	if req.SubmittedAt != nil {
		resp.SubmittedAt = req.SubmittedAt.Format(time.RFC3339)
	}
	if req.ReviewedAt != nil {
		resp.ReviewedAt = req.ReviewedAt.Format(time.RFC3339)
	}

	if includeAdminNotes {
		resp.ReviewNotes = req.ReviewNotes
		resp.AdminNotes = req.AdminNotes
		resp.InfoRequestedFields = req.InfoRequestedFields
	}

	if includeInvitationMeta {
		var invite models.OnboardingInvitation
		if err := db.Where("tenant_id = ? AND status IN ?", req.TenantID, []string{"INVITED", "PENDING_SIGNUP"}).Order("created_at desc").First(&invite).Error; err == nil {
			resp.InvitationStatus = invite.Status
			resp.InvitationExpiresAt = invite.ExpiresAt.Format(time.RFC3339)
			resp.AdminSetupLink = fmt.Sprintf("%s/onboarding/claim?token=%s", frontendURL, invite.Token)
		}
	}

	if includeTimeline {
		resp.Timeline = buildTimeline(db, req)
	}

	return resp
}

// buildTimeline fetches and formats the audit logs for a specific onboarding request.
func buildTimeline(db *gorm.DB, req models.OnboardingRequest) []TimelineEvent {
	var logs []models.AuditLog
	// Retrieve all logs matching this resource ID
	err := db.Where("resource = ? AND resource_id = ?", "onboarding_requests", req.ID.String()).Order("created_at asc").Find(&logs).Error
	if err != nil {
		return []TimelineEvent{}
	}

	events := make([]TimelineEvent, 0, len(logs))
	for _, l := range logs {
		actor := "ControlHub" // reviewer actions are saved without a user
		var user models.User
		if l.UserID != uuid.Nil && db.Where("id = ?", l.UserID).First(&user).Error == nil {
			actor = user.FirstName + " " + user.LastName
		}

		events = append(events, TimelineEvent{
			ID:         l.ID.String(),
			Action:     l.Action,
			Resource:   l.Resource,
			ResourceID: l.ResourceID,
			Details:    l.Details,
			ActorLabel: actor,
			CreatedAt:  l.CreatedAt.Format(time.RFC3339),
		})
	}
	return events
}

// writeAuditLog safely logs user and system activities without risking database constraint rollbacks.
func (s *service) writeAuditLog(dbConn *gorm.DB, tenantID string, action, resource, resourceID, details string) {
	// Always perform audit logging using a separate, non-transactional database session
	// to prevent FK constraint failures from poisoning a main database transaction.
	var u models.User
	var userID uuid.UUID

	// Check if a valid user exists for this tenant
	if err := dbConn.Where("tenant_id = ?", tenantID).First(&u).Error; err == nil {
		userID = u.ID
	} else {
		// Log system actions using local logger and return early (avoid foreign key error)
		s.app.Logger.Infof("[SYSTEM-AUDIT] Tenant: %s, Action: %s, Resource: %s/%s, Details: %s",
			tenantID, action, resource, resourceID, details)
		return
	}

	auditLog := models.AuditLog{
		UserID:     userID,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		Details:    details,
	}
	auditLog.TenantID = tenantID

	// Wrap in a separate database session
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.app.Logger.Errorf("[AUDIT] Panic occurred while writing audit log: %v", r)
			}
		}()

		// Write using the unified database client
		if err := db.GetDB().Create(&auditLog).Error; err != nil {
			s.app.Logger.Warnf("[AUDIT] Failed to save database audit log (non-blocking): %v", err)
		}
	}()
}

// writeReviewerAuditLog records an action taken from ControlHub. ControlHub
// reviewers are not users of the company, so the row has no user and the
// timeline shows it as ControlHub. It is saved even before the company has a user.
func (s *service) writeReviewerAuditLog(tenantID, action, resource, resourceID, details string) {
	auditLog := models.AuditLog{Action: action, Resource: resource, ResourceID: resourceID, Details: details}
	auditLog.TenantID = tenantID
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.app.Logger.Errorf("[AUDIT] Panic occurred while writing audit log: %v", r)
			}
		}()
		if err := db.GetDB().Omit("UserID").Create(&auditLog).Error; err != nil {
			s.app.Logger.Warnf("[AUDIT] Failed to save database audit log (non-blocking): %v", err)
		}
	}()
}

// ensureAllDocumentsVerified returns an error if any compliance document is still pending or rejected.
func (s *service) ensureAllDocumentsVerified(dbConn *gorm.DB, requestID uuid.UUID) error {
	var count int64
	dbConn.Model(&models.OnboardingDocument{}).
		Where("onboarding_request_id = ? AND verification_status NOT IN ('VERIFIED', ?)", requestID, docSuperseded).
		Count(&count)

	if count > 0 {
		return errors.New("cannot approve onboarding — all compliance documents must be verified first")
	}
	return nil
}

// syncTenantFromOnboarding activates the tenant record and synchronizes visual/functional properties.
func syncTenantFromOnboarding(tx *gorm.DB, request models.OnboardingRequest, activate bool) error {
	var t models.Tenant
	if err := tx.Where("id = ?", request.TenantID).First(&t).Error; err != nil {
		return err
	}

	t.Name = request.CompanyName
	if activate {
		t.Status = "active"
	}

	// Update corporate visual branding config
	defaultBranding := models.TenantBranding{
		PrimaryColor:     "#1E2E70", // Premium corporate blue
		SecondaryColor:   "#febb00", // Accent gold
		AccentColor:      "#0f172a", // Dark slate
		DestructiveColor: "#dc2626", // Semantic red
		SuccessColor:     "#10b981", // Semantic green
		ShortName:        request.CompanyName,
		LongName:         request.CompanyName,
		Tagline:          "Commercial Operations Portal",
	}

	defaultConfig := models.TenantConfig{
		Branding: defaultBranding,
		Settings: models.TenantSettings{
			AllowPublicRegistration: false,
			Enforce2FA:              false,
		},
	}

	configJSON, _ := json.Marshal(defaultConfig)
	t.Config = string(configJSON)

	return tx.Save(&t).Error
}

// seedTenantMetadata triggers full DB seeding for roles, permissions, and dashboards.
func (s *service) seedTenantMetadata(tx *gorm.DB, tenantID string) error {
	s.app.Logger.Infof("[Onboarding] Seeding tenant metadata for: %s", tenantID)

	// 1. Seed RBAC redesign permissions & system roles.
	// No demo admin — the real admin is created when the invitation is claimed.
	if err := db.SeedRBACRedesign(tx, tenantID, s.app.Config, s.app.Logger, false); err != nil {
		return fmt.Errorf("failed to seed RBAC roles/permissions: %w", err)
	}

	// 2. Seed backward-compatible legacy roles (finance, hr, dept head)
	if err := db.SeedTenantDB(tx, tenantID, s.app.Config, s.app.Logger); err != nil {
		return fmt.Errorf("failed to seed legacy organizational roles: %w", err)
	}

	// 3. Seed dashboard cards
	if err := db.SeedDashboardCards(tx, tenantID, s.app.Logger); err != nil {
		return fmt.Errorf("failed to seed tenant dashboard cards: %w", err)
	}

	return nil
}

// minPasswordLength matches the rest of the app (modules/auth requires min=8).
const minPasswordLength = 8

// validateSubmission checks the fields a submitted request must have.
func validateSubmission(req SubmitRequest) error {
	missing := []string{}
	for _, f := range []struct{ name, v string }{
		{"company name", req.CompanyName}, {"company type", req.CompanyType}, {"registration number", req.RegistrationNumber},
		{"location", req.Location}, {"district", req.District}, {"province", req.Province},
		{"contact email", req.ContactEmail}, {"contact phone", req.ContactPhone}, {"commercial lead", req.CommercialLead},
	} {
		if strings.TrimSpace(f.v) == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("required before submitting: %s", strings.Join(missing, ", "))
	}
	if _, err := mail.ParseAddress(strings.TrimSpace(req.ContactEmail)); err != nil {
		return errors.New("contact email is not a valid email address")
	}
	return nil
}

// Submit handles saving and submitting a client's corporate details.
func (s *service) Submit(dbConn *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error) {
	var request models.OnboardingRequest
	// The row is locked so a reviewer decision made at the same moment cannot be overwritten.
	if err := dbConn.Transaction(func(tx *gorm.DB) error {
		var err error
		request, err = submitTx(tx, tenantID, req)
		return err
	}); err != nil {
		return nil, err
	}

	// Send notification email
	_ = s.app.Email.SendEmail(
		request.ContactEmail,
		"360IQ B2B CRM: Corporate Registration Received",
		fmt.Sprintf(
			"Dear %s,\n\nWe have received your B2B CRM corporate registration for '%s'. Our compliance team will review your incorporation details and NDA documents.\n\nYou will be notified via email of any updates.\n\nBest regards,\n360IQ Platform Team",
			request.CommercialLead, request.CompanyName,
		),
	)

	s.writeAuditLog(dbConn, tenantID, "SUBMIT", "onboarding_requests", request.ID.String(), fmt.Sprintf("Corporate client '%s' submitted onboarding details", request.CompanyName))

	var docs []models.OnboardingDocument
	dbConn.Where("tenant_id = ?", tenantID).Find(&docs)

	return toOnboardingResponse(dbConn, request, docs, false, false, false, s.frontendBaseURL()), nil
}

func submitTx(dbConn *gorm.DB, tenantID string, req SubmitRequest) (models.OnboardingRequest, error) {
	var request models.OnboardingRequest
	err := dbConn.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", tenantID).First(&request).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return request, err
	}

	if err == gorm.ErrRecordNotFound {
		request = models.OnboardingRequest{
			TenantID: tenantID,
			State:    "REGISTERED",
		}
	}

	if !editableStates[request.State] {
		return request, fmt.Errorf("cannot submit onboarding while in %s state", request.State)
	}

	if request.State != "SUBMITTED" {
		if err := validateTransition(request.State, "SUBMITTED"); err != nil {
			return request, err
		}
		request.State = "SUBMITTED"
	}

	// A draft may be incomplete; a submission may not. The binding tags are not enforced by the server.
	if err := validateSubmission(req); err != nil {
		return request, err
	}

	// Enforce uploading at least one document for this request before submission
	var docCount int64
	dbConn.Model(&models.OnboardingDocument{}).Where("tenant_id = ? AND onboarding_request_id = ?", tenantID, request.ID).Count(&docCount)
	if docCount == 0 {
		return request, errors.New("at least one corporate compliance document (e.g. PACRA Incorporation Certificate) must be uploaded before submitting")
	}

	// Marshalling JSON configuration fields
	verticalsJSON, _ := json.Marshal(req.IndustryVerticals)
	integrationsJSON, _ := json.Marshal(req.IntegrationsConfig)

	request.CompanyName = strings.TrimSpace(req.CompanyName)
	request.CompanyType = strings.TrimSpace(req.CompanyType)
	request.RegistrationNumber = strings.TrimSpace(req.RegistrationNumber)
	request.TaxNumber = strings.TrimSpace(req.TaxNumber)
	request.Location = strings.TrimSpace(req.Location)
	request.District = strings.TrimSpace(req.District)
	request.Province = strings.TrimSpace(req.Province)
	request.ContactEmail = strings.ToLower(strings.TrimSpace(req.ContactEmail))
	request.ContactPhone = strings.TrimSpace(req.ContactPhone)
	request.CommercialLead = strings.TrimSpace(req.CommercialLead)

	request.IndustryVerticals = string(verticalsJSON)
	request.ExpectedPipeline = req.ExpectedPipeline
	request.SalesTeamSize = req.SalesTeamSize
	request.IntegrationsConfig = string(integrationsJSON)

	now := time.Now()
	request.SubmittedAt = &now

	return request, dbConn.Save(&request).Error
}

// draftStates are the states in which the company may save an unfinished registration:
// before the first submission, and after a reviewer asked for changes or rejected it.
var draftStates = map[string]bool{"REGISTERED": true, "INFO_REQUESTED": true, "REJECTED": true}

// UpdateDraft saves draft information without changing the state.
func (s *service) UpdateDraft(dbConn *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error) {
	var request models.OnboardingRequest
	if err := dbConn.Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", tenantID).First(&request).Error
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		if err == gorm.ErrRecordNotFound {
			request = models.OnboardingRequest{TenantID: tenantID, State: "REGISTERED"}
		} else if !draftStates[request.State] {
			return fmt.Errorf("the registration cannot be changed while it is %s", strings.ToLower(strings.ReplaceAll(request.State, "_", " ")))
		}
		applyDraft(&request, req)
		return tx.Save(&request).Error
	}); err != nil {
		return nil, err
	}

	s.writeAuditLog(dbConn, tenantID, "UPDATE_DRAFT", "onboarding_requests", request.ID.String(), "Corporate client saved onboarding draft")

	var docs []models.OnboardingDocument
	dbConn.Where("tenant_id = ?", tenantID).Find(&docs)

	return toOnboardingResponse(dbConn, request, docs, false, false, false, s.frontendBaseURL()), nil
}

func applyDraft(request *models.OnboardingRequest, req SubmitRequest) {
	verticalsJSON, _ := json.Marshal(req.IndustryVerticals)
	integrationsJSON, _ := json.Marshal(req.IntegrationsConfig)

	request.CompanyName = strings.TrimSpace(req.CompanyName)
	request.CompanyType = strings.TrimSpace(req.CompanyType)
	request.RegistrationNumber = strings.TrimSpace(req.RegistrationNumber)
	request.TaxNumber = strings.TrimSpace(req.TaxNumber)
	request.Location = strings.TrimSpace(req.Location)
	request.District = strings.TrimSpace(req.District)
	request.Province = strings.TrimSpace(req.Province)
	request.ContactEmail = strings.ToLower(strings.TrimSpace(req.ContactEmail))
	request.ContactPhone = strings.TrimSpace(req.ContactPhone)
	request.CommercialLead = strings.TrimSpace(req.CommercialLead)

	request.IndustryVerticals = string(verticalsJSON)
	request.ExpectedPipeline = req.ExpectedPipeline
	request.SalesTeamSize = req.SalesTeamSize
	request.IntegrationsConfig = string(integrationsJSON)
}

// UploadDocument accepts and verifies compliance files via MinIO.
func (s *service) UploadDocument(dbConn *gorm.DB, tenantID string, docType string, filename string, size int64, fileData []byte) (*DocumentDTO, error) {
	if !allowedDocTypes[docType] {
		return nil, fmt.Errorf("document type '%s' is not allowed", docType)
	}

	// Max size check: 10MB
	if size > 10*1024*1024 {
		return nil, errors.New("document size exceeds 10MB limit")
	}

	var request models.OnboardingRequest
	err := dbConn.Where("tenant_id = ?", tenantID).First(&request).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}

	if err == gorm.ErrRecordNotFound {
		// Auto-initialize a draft onboarding record
		request = models.OnboardingRequest{
			TenantID:           tenantID,
			CompanyName:        "Draft Registration",
			CompanyType:        "PENDING",
			RegistrationNumber: "PENDING",
			Location:           "PENDING",
			District:           "PENDING",
			Province:           "PENDING",
			ContactEmail:       "pending@onboarding.com",
			ContactPhone:       "PENDING",
			State:              "REGISTERED",
		}
		if dbErr := dbConn.Create(&request).Error; dbErr != nil {
			return nil, dbErr
		}
	} else if !editableStates[request.State] {
		return nil, errors.New("cannot upload files while onboarding profile is locked")
	}

	var docCount int64
	dbConn.Model(&models.OnboardingDocument{}).Where("onboarding_request_id = ? AND verification_status <> ?", request.ID, docSuperseded).Count(&docCount)
	if docCount >= 10 {
		return nil, errors.New("maximum of 10 verification files allowed")
	}

	hasher := sha256.New()
	hasher.Write(fileData)
	fileHash := hex.EncodeToString(hasher.Sum(nil))

	// Write to S3/MinIO using the app's upload client
	header := &multipart.FileHeader{
		Filename: filename,
		Size:     size,
	}

	// Create a mockMultipartFile to satisfy multipart.File interface
	fileWrapper := mockMultipartFile{Reader: bytes.NewReader(fileData)}

	filePath, err := s.app.Upload.UploadFile(fileWrapper, header, tenantID, "onboarding")

	if err != nil {
		return nil, fmt.Errorf("failed to save compliance file to MinIO: %w", err)
	}

	doc := models.OnboardingDocument{
		OnboardingRequestID: request.ID,
		TenantID:            tenantID,
		DocumentType:        docType,
		FilePath:            filePath,
		FileHash:            fileHash,
		FileSize:            size,
		VerificationStatus:  "PENDING",
	}

	if err := dbConn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&doc).Error; err != nil {
			return err
		}
		// a new file replaces a rejected one of the same type
		return tx.Model(&models.OnboardingDocument{}).
			Where("onboarding_request_id = ? AND document_type = ? AND verification_status = ? AND id <> ?", request.ID, docType, "REJECTED", doc.ID).
			Update("verification_status", docSuperseded).Error
	}); err != nil {
		return nil, err
	}

	s.writeAuditLog(dbConn, tenantID, "UPLOAD_DOCUMENT", "onboarding_documents", doc.ID.String(), fmt.Sprintf("Uploaded compliance file of type '%s'", docType))

	return &DocumentDTO{
		ID:                 doc.ID.String(),
		TenantID:           doc.TenantID,
		DocumentType:       doc.DocumentType,
		FilePath:           doc.FilePath,
		FileSize:           doc.FileSize,
		VerificationStatus: doc.VerificationStatus,
		CreatedAt:          doc.CreatedAt.Format(time.RFC3339),
	}, nil
}

// GetStatus returns the current onboarding state for a tenant.
func (s *service) GetStatus(dbConn *gorm.DB, tenantID string) (*OnboardingResponse, error) {
	var request models.OnboardingRequest
	err := dbConn.Where("tenant_id = ?", tenantID).First(&request).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return &OnboardingResponse{
				State:    "REGISTERED",
				TenantID: tenantID,
			}, nil
		}
		return nil, err
	}

	var docs []models.OnboardingDocument
	dbConn.Where("onboarding_request_id = ?", request.ID).Find(&docs)

	resp := toOnboardingResponse(dbConn, request, docs, true, false, false, s.frontendBaseURL())
	resp.AdminNotes = "" // reviewer-only; the company gets review_notes and info_requested_fields
	return resp, nil
}

// GetTimeline lists timeline logs.
func (s *service) GetTimeline(dbConn *gorm.DB, tenantID string) ([]TimelineEvent, error) {
	var request models.OnboardingRequest
	if err := dbConn.Where("tenant_id = ?", tenantID).First(&request).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return []TimelineEvent{}, nil
		}
		return nil, err
	}
	return buildTimeline(dbConn, request), nil
}

// GetDocumentBytes retrieves file streams from MinIO storage.
func (s *service) GetDocumentBytes(dbConn *gorm.DB, bucket, object, tenantID string, adminAccess bool) ([]byte, error) {
	if bucket == "" || object == "" {
		return nil, errors.New("bucket and object key are required")
	}

	if !adminAccess && (tenantID == "" || tenantID != bucket) {
		return nil, errors.New("access denied - cannot download foreign documents")
	}

	var doc models.OnboardingDocument
	if err := dbConn.Where("tenant_id = ? AND file_path = ?", bucket, object).First(&doc).Error; err != nil {
		return nil, errors.New("document not found")
	}

	obj, err := s.app.Upload.GetFile(bucket, object)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve file from storage: %w", err)
	}
	defer obj.Close()

	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, err
	}

	hasher := sha256.New()
	hasher.Write(data)
	if hex.EncodeToString(hasher.Sum(nil)) != doc.FileHash {
		return nil, errors.New("file checksum integrity check failed")
	}

	return data, nil
}

// InitiateOnboarding provisions a new tenant and generates a pending onboarding request and claim setup token.
func (s *service) InitiateOnboarding(dbConn *gorm.DB, companyName string, contactEmail string) (*OnboardingResponse, error) {
	// one transaction: a failure leaves no half-created tenant behind
	var resp *OnboardingResponse
	err := dbConn.Transaction(func(tx *gorm.DB) error {
		r, err := s.initiate(tx, companyName, contactEmail)
		resp = r
		return err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *service) initiate(dbConn *gorm.DB, companyName string, contactEmail string) (*OnboardingResponse, error) {
	tenant := models.Tenant{
		Name:     companyName,
		Status:   "inactive", // inactive until onboarding request is APPROVED & ACTIVE!
		Type:     "company",
		Config:   "{}",
		Features: "{}",
	}
	tenant.ID = uuid.New()
	if err := dbConn.Create(&tenant).Error; err != nil {
		return nil, fmt.Errorf("failed to create tenant: %v", err)
	}
	tenantID := tenant.ID.String()

	// Seed roles, permissions, and dashboards now so the claimed admin account
	// can be created later — users.role_slug has an FK onto the tenant's roles.
	if err := s.seedTenantMetadata(dbConn, tenantID); err != nil {
		return nil, fmt.Errorf("failed to seed tenant metadata: %v", err)
	}

	req := models.OnboardingRequest{
		TenantID:     tenantID,
		CompanyName:  companyName,
		CompanyType:  "company",
		ContactEmail: contactEmail,
		State:        "REGISTERED",
	}
	req.ID = uuid.New()
	if err := dbConn.Create(&req).Error; err != nil {
		return nil, fmt.Errorf("failed to create onboarding request: %v", err)
	}

	tokenBytes := make([]byte, 32)
	_, _ = rand.Read(tokenBytes)
	token := hex.EncodeToString(tokenBytes)

	invitation := models.OnboardingInvitation{
		TenantID:  tenantID,
		Email:     contactEmail,
		Token:     token,
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour),
		Status:    "PENDING_SIGNUP",
	}
	invitation.ID = uuid.New()
	if err := dbConn.Create(&invitation).Error; err != nil {
		return nil, fmt.Errorf("failed to create onboarding invitation: %v", err)
	}

	setupLink := fmt.Sprintf("%s/onboarding/claim?token=%s", s.frontendBaseURL(), token)
	resp := toOnboardingResponse(dbConn, req, nil, false, true, false, s.frontendBaseURL())
	resp.AdminSetupLink = setupLink

	_ = s.app.Email.SendEmail(
		contactEmail,
		"360IQ B2B CRM: Setup Your Corporate Admin Credentials",
		fmt.Sprintf(
			"Dear Administrator,\n\nA corporate workspace has been provisioned for '%s'.\n\n1. Setup your admin account:\n%s\n\n2. Log in to dashboard:\n%s/login\n\nThis setup link is valid for 7 days.",
			companyName, setupLink, s.frontendBaseURL(),
		),
	)

	s.writeReviewerAuditLog(tenantID, "INITIATED", "onboarding_requests", req.ID.String(),
		"Onboarding request initiated by platform administrator")

	return resp, nil
}

// AdminList lists onboarding requests with optional filters.
func (s *service) AdminList(dbConn *gorm.DB, stateFilter, listScope string, page int, pageSize int) ([]OnboardingResponse, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var requests []models.OnboardingRequest
	var total int64

	query := dbConn.Model(&models.OnboardingRequest{})
	if listScope == "unclaimed" {
		// companies whose setup link nobody has used yet, which the actionable list hides
		query = query.Where("state = ? AND NOT EXISTS (SELECT 1 FROM onboarding_invitations i WHERE i.tenant_id = onboarding_requests.tenant_id AND i.status = ?)", "REGISTERED", "CLAIMED")
	} else if stateFilter != "" {
		query = query.Where("state = ?", stateFilter)
	} else if listScope == "actionable" {
		query = query.Where("state NOT IN ?", []string{"REGISTERED", "ACTIVE", "DEACTIVATED"})
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	if err := query.Order("created_at desc").Offset(offset).Limit(pageSize).Find(&requests).Error; err != nil {
		return nil, 0, err
	}

	responses := make([]OnboardingResponse, 0, len(requests))
	for _, req := range requests {
		var docs []models.OnboardingDocument
		dbConn.Where("onboarding_request_id = ?", req.ID).Find(&docs)
		responses = append(responses, *toOnboardingResponse(dbConn, req, docs, true, true, false, s.frontendBaseURL()))
	}

	return responses, total, nil
}

// AdminGet returns detailed single onboarding record.
func (s *service) AdminGet(dbConn *gorm.DB, requestID string) (*OnboardingResponse, error) {
	var req models.OnboardingRequest
	if err := dbConn.Where("id = ?", requestID).First(&req).Error; err != nil {
		return nil, err
	}

	var docs []models.OnboardingDocument
	dbConn.Where("onboarding_request_id = ?", req.ID).Find(&docs)

	return toOnboardingResponse(dbConn, req, docs, true, true, true, s.frontendBaseURL()), nil
}

// AdminVerifyDocument updates document verification reviews.
func (s *service) AdminVerifyDocument(dbConn *gorm.DB, documentID string, adminUserID string, req VerifyDocumentRequest) (*DocumentDTO, error) {
	if req.Status != "VERIFIED" && req.Status != "REJECTED" {
		return nil, errors.New("document status must be VERIFIED or REJECTED")
	}

	var doc models.OnboardingDocument
	if err := dbConn.Where("id = ?", documentID).First(&doc).Error; err != nil {
		return nil, err
	}

	doc.VerificationStatus = req.Status
	doc.RejectionReason = req.Reason

	if err := dbConn.Save(&doc).Error; err != nil {
		return nil, err
	}

	s.writeReviewerAuditLog(doc.TenantID, "VERIFY_DOCUMENT", "onboarding_documents", doc.ID.String(),
		fmt.Sprintf("Compliance document verified: %s, Reason: %s", req.Status, req.Reason))

	return &DocumentDTO{
		ID:                 doc.ID.String(),
		TenantID:           doc.TenantID,
		DocumentType:       doc.DocumentType,
		FilePath:           doc.FilePath,
		FileSize:           doc.FileSize,
		VerificationStatus: doc.VerificationStatus,
		RejectionReason:    doc.RejectionReason,
		CreatedAt:          doc.CreatedAt.Format(time.RFC3339),
	}, nil
}

// AdminTransition executes state machine modifications on onboarding request.
func (s *service) AdminTransition(dbConn *gorm.DB, requestID string, adminUserID string, req AdminTransitionRequest) (*OnboardingResponse, error) {
	var request models.OnboardingRequest
	if err := dbConn.Where("id = ?", requestID).First(&request).Error; err != nil {
		return nil, err
	}

	if request.State == req.State {
		var docs []models.OnboardingDocument
		dbConn.Where("onboarding_request_id = ?", request.ID).Find(&docs)
		return toOnboardingResponse(dbConn, request, docs, true, true, false, s.frontendBaseURL()), nil
	}

	if err := validateTransition(request.State, req.State); err != nil {
		return nil, err
	}

	previousState := request.State

	if req.State == "APPROVED" {
		if err := s.ensureAllDocumentsVerified(dbConn, request.ID); err != nil {
			return nil, err
		}
	}

	if req.State == "INFO_REQUESTED" && strings.TrimSpace(req.InfoRequestedFields) == "" && strings.TrimSpace(req.Notes) == "" {
		return nil, errors.New("info_requested_fields or review notes are required when requesting info")
	}

	request.State = req.State
	now := time.Now()
	request.ReviewedAt = &now
	adminUUID, _ := uuid.Parse(adminUserID)
	request.ReviewedBy = &adminUUID

	if strings.TrimSpace(req.Notes) != "" {
		request.ReviewNotes = req.Notes
	}
	if strings.TrimSpace(req.AdminNotes) != "" {
		request.AdminNotes = req.AdminNotes
	}
	if req.State == "INFO_REQUESTED" {
		request.InfoRequestedFields = req.InfoRequestedFields
	}

	err := dbConn.Transaction(func(tx *gorm.DB) error {
		// Decide on the row as it is now: a claim or another reviewer may have changed it since it was read.
		var current models.OnboardingRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", request.ID).First(&current).Error; err != nil {
			return err
		}
		if current.State != previousState {
			return fmt.Errorf("the request changed to %s while you were working; reload and try again", current.State)
		}
		if err := tx.Save(&request).Error; err != nil {
			return err
		}

		if req.State == "APPROVED" {
			// Seed all permissions, roles, and dashboards for the corporate client
			if err := s.seedTenantMetadata(tx, request.TenantID); err != nil {
				return err
			}

			// Only a reviewer's approval can make the company ACTIVE. The admin to promote
			// is the user who claimed the setup link, whatever email they used; a user who
			// merely has the contact email is not promoted.
			var claimed models.OnboardingInvitation
			var admin models.User
			haveAdmin := false
			if tx.Where("tenant_id = ? AND status = ? AND claimed_user_id IS NOT NULL", request.TenantID, "CLAIMED").
				Order("updated_at DESC").First(&claimed).Error == nil && claimed.ClaimedUserID != nil {
				haveAdmin = tx.Where("id = ? AND tenant_id = ?", *claimed.ClaimedUserID, request.TenantID).First(&admin).Error == nil
			}
			if haveAdmin {
				request.State = "ACTIVE"
				if err := tx.Save(&request).Error; err != nil {
					return err
				}
				admin.RoleSlug = "super_admin"
				admin.IsActive = true
				if err := tx.Save(&admin).Error; err != nil {
					return err
				}
				if err := syncTenantFromOnboarding(tx, request, true); err != nil {
					return err
				}
			} else {
				tokenBytes := make([]byte, 32)
				_, _ = rand.Read(tokenBytes)
				token := hex.EncodeToString(tokenBytes)

				tx.Model(&models.OnboardingInvitation{}).
					Where("tenant_id = ? AND status IN ?", request.TenantID, []string{"INVITED", "PENDING_SIGNUP"}).
					Update("status", "EXPIRED")
				// the address the first setup link went to, not whatever the contact email was edited to
				inviteEmail := request.ContactEmail
				var first models.OnboardingInvitation
				if tx.Where("tenant_id = ?", request.TenantID).Order("created_at ASC").First(&first).Error == nil && first.Email != "" {
					inviteEmail = first.Email
				}
				invitation := models.OnboardingInvitation{
					TenantID:  request.TenantID,
					Email:     inviteEmail,
					Token:     token,
					ExpiresAt: time.Now().Add(7 * 24 * time.Hour),
					Status:    "PENDING_SIGNUP",
				}
				if err := tx.Create(&invitation).Error; err != nil {
					return err
				}
				toInvite := request
				toInvite.ContactEmail = inviteEmail
				s.sendApprovalEmail(toInvite, token)
			}
		}

		if req.State == "APPROVED" {
			if err := syncTenantFromOnboarding(tx, request, false); err != nil {
				return err
			}
		}

		switch req.State {
		case "SUSPENDED", "DEACTIVATED":
			tx.Model(&models.Tenant{}).Where("id = ?", request.TenantID).Update("status", "inactive")
			// remember which users this switched off, so reactivation restores exactly those
			tx.Model(&models.User{}).Where("tenant_id = ? AND is_active", request.TenantID).
				Updates(map[string]interface{}{"is_active": false, "disabled_by_onboarding": true})
		case "ACTIVE":
			if err := syncTenantFromOnboarding(tx, request, true); err != nil {
				return err
			}
			if previousState == "SUSPENDED" {
				if err := tx.Model(&models.User{}).Where("tenant_id = ? AND disabled_by_onboarding", request.TenantID).
					Updates(map[string]interface{}{"is_active": true, "disabled_by_onboarding": false}).Error; err != nil {
					return err
				}
			}
		}

		// Email triggers
		emailSubject := ""
		emailBody := ""
		switch request.State {
		case "UNDER_REVIEW":
			emailSubject = "360IQ B2B CRM: Your Corporate Profile is Under Review"
			emailBody = fmt.Sprintf("Dear %s,\n\nYour corporate registration for '%s' is now under review. We will verify your documentation and notify you shortly.\n\nBest regards,\n360IQ Platform Team", request.CommercialLead, request.CompanyName)
		case "INFO_REQUESTED":
			emailSubject = "360IQ B2B CRM: Additional Information Required"
			emailBody = fmt.Sprintf("Dear %s,\n\nWe require additional details/documents for your registration '%s'.\n\nRequired corrections: %s\n\nNotes: %s\n\nPlease log in and update your submission.\n\nBest regards,\n360IQ Platform Team", request.CommercialLead, request.CompanyName, req.InfoRequestedFields, req.Notes)
		case "REJECTED":
			emailSubject = "360IQ B2B CRM: Corporate Registration Rejected"
			emailBody = fmt.Sprintf("Dear %s,\n\nUnfortunately, your corporate profile for '%s' was rejected.\n\nReason: %s\n\nYou may reapply by resolving the issues and resubmitting.\n\nBest regards,\n360IQ Platform Team", request.CommercialLead, request.CompanyName, req.Notes)
		case "SUSPENDED":
			emailSubject = "360IQ B2B CRM: Account Suspended"
			emailBody = fmt.Sprintf("Dear %s,\n\nYour company account '%s' has been suspended.\n\nReason: %s\n\nContact support for assistance.", request.CommercialLead, request.CompanyName, req.Notes)
		case "DEACTIVATED":
			if previousState == "ACTIVE" || previousState == "SUSPENDED" {
				emailSubject = "360IQ B2B CRM: Account Deactivated"
				emailBody = fmt.Sprintf("Dear %s,\n\nYour corporate profile for '%s' has been deactivated.\n\nReason: %s", request.CommercialLead, request.CompanyName, req.Notes)
			}
		case "ACTIVE":
			emailSubject = "360IQ B2B CRM: Corporate Profile is Active"
			emailBody = fmt.Sprintf("Dear %s,\n\nCongratulations! Your corporate profile for '%s' is now fully active. You can log in and start using your CRM portal.\n\nPortal link: %s/login", request.CommercialLead, request.CompanyName, s.frontendBaseURL())
		}

		if emailSubject != "" {
			_ = s.app.Email.SendEmail(request.ContactEmail, emailSubject, emailBody)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	// Write audit log safely after GORM transaction successfully commits.
	s.writeReviewerAuditLog(request.TenantID, "TRANSITION_STATE", "onboarding_requests", request.ID.String(),
		fmt.Sprintf("State transitioned from %s to %s. Reviewer notes: %s", previousState, req.State, req.Notes))

	var docs []models.OnboardingDocument
	dbConn.Where("onboarding_request_id = ?", request.ID).Find(&docs)

	return toOnboardingResponse(dbConn, request, docs, true, true, false, s.frontendBaseURL()), nil
}

// AdminResendInvitation issues a fresh setup token and claim link.
func (s *service) AdminResendInvitation(dbConn *gorm.DB, requestID string, adminUserID string, req ResendInvitationRequest) error {
	var request models.OnboardingRequest
	if err := dbConn.Where("id = ?", requestID).First(&request).Error; err != nil {
		return err
	}

	// Only an unclaimed setup link can be resent, and only before the company is active: resending to
	// another address for a running company would create a second administrator.
	switch request.State {
	case "REGISTERED", "SUBMITTED", "UNDER_REVIEW", "INFO_REQUESTED", "REJECTED", "APPROVED":
		var claimed int64
		dbConn.Model(&models.OnboardingInvitation{}).Where("tenant_id = ? AND status = ?", request.TenantID, "CLAIMED").Count(&claimed)
		if claimed > 0 {
			return errors.New("the setup link has already been claimed")
		}
	default:
		return fmt.Errorf("invitations cannot be resent for a %s company", request.State)
	}

	targetEmail := request.ContactEmail
	if strings.TrimSpace(req.Email) != "" {
		targetEmail = strings.ToLower(strings.TrimSpace(req.Email))
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}
	token := hex.EncodeToString(tokenBytes)

	invitation := models.OnboardingInvitation{
		TenantID:  request.TenantID,
		Email:     targetEmail,
		Token:     token,
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour),
		Status:    "PENDING_SIGNUP",
	}

	// The old links are expired only if the new one was emailed; otherwise nothing changes.
	if err := dbConn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.OnboardingInvitation{}).
			Where("tenant_id = ? AND status IN ?", request.TenantID, []string{"INVITED", "PENDING_SIGNUP"}).
			Update("status", "EXPIRED").Error; err != nil {
			return err
		}
		if err := tx.Create(&invitation).Error; err != nil {
			return err
		}
		claimURL := fmt.Sprintf("%s/onboarding/claim?token=%s", s.frontendBaseURL(), token)
		if err := s.app.Email.SendEmail(
			targetEmail,
			"360IQ B2B CRM: Setup Your Corporate Admin Credentials",
			fmt.Sprintf(
				"Dear Administrator,\n\nA new corporate setup token has been issued for '%s'.\n\n1. Setup your admin account:\n%s\n\n2. Log in to dashboard:\n%s/login\n\nThis token is valid for 7 days.",
				request.CompanyName, claimURL, s.frontendBaseURL(),
			),
		); err != nil {
			return fmt.Errorf("the email could not be sent, so the current setup link still works: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	s.writeReviewerAuditLog(request.TenantID, "RESEND_INVITATION", "onboarding_invitations", invitation.ID.String(),
		fmt.Sprintf("Invitation resent to: %s", targetEmail))

	return nil
}

// AdminGetTimeline lists timeline.
func (s *service) AdminGetTimeline(dbConn *gorm.DB, requestID string) ([]TimelineEvent, error) {
	var request models.OnboardingRequest
	if err := dbConn.Where("id = ?", requestID).First(&request).Error; err != nil {
		return nil, err
	}
	return buildTimeline(dbConn, request), nil
}

// AdminExport dumps records in CSV format.
func (s *service) AdminExport(dbConn *gorm.DB, stateFilter string) ([]byte, error) {
	query := dbConn.Model(&models.OnboardingRequest{})
	if stateFilter != "" {
		query = query.Where("state = ?", stateFilter)
	}

	var requests []models.OnboardingRequest
	if err := query.Order("created_at desc").Find(&requests).Error; err != nil {
		return nil, err
	}

	buf := &bytes.Buffer{}
	w := csv.NewWriter(buf)
	_ = w.Write([]string{"id", "tenant_id", "company_name", "company_type", "registration_number", "district", "province", "contact_email", "state", "submitted_at", "reviewed_at"})

	for _, req := range requests {
		subAt := ""
		if req.SubmittedAt != nil {
			subAt = req.SubmittedAt.Format(time.RFC3339)
		}
		revAt := ""
		if req.ReviewedAt != nil {
			revAt = req.ReviewedAt.Format(time.RFC3339)
		}

		_ = w.Write([]string{
			req.ID.String(),
			req.TenantID,
			req.CompanyName,
			req.CompanyType,
			req.RegistrationNumber,
			req.District,
			req.Province,
			req.ContactEmail,
			req.State,
			subAt,
			revAt,
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// PreviewInvitation displays invitation summary before claiming.
func (s *service) PreviewInvitation(dbConn *gorm.DB, token string) (*InvitationPreviewResponse, error) {
	resp := &InvitationPreviewResponse{Valid: false}
	if strings.TrimSpace(token) == "" {
		return resp, nil
	}

	var invite models.OnboardingInvitation
	if err := dbConn.Where("token = ?", token).First(&invite).Error; err != nil {
		return resp, nil
	}

	if invite.Status != "INVITED" && invite.Status != "PENDING_SIGNUP" {
		return resp, nil
	}

	if time.Now().After(invite.ExpiresAt) {
		invite.Status = "EXPIRED"
		_ = dbConn.Save(&invite)
		return resp, nil
	}

	var req models.OnboardingRequest
	if err := dbConn.Where("tenant_id = ?", invite.TenantID).First(&req).Error; err != nil {
		return resp, nil
	}

	resp.Valid = true
	resp.Email = invite.Email
	resp.CompanyName = req.CompanyName

	var existingUser models.User
	if err := dbConn.Where("email = ? AND tenant_id = ?", strings.ToLower(invite.Email), invite.TenantID).First(&existingUser).Error; err == nil {
		resp.ExistingAccount = true
		resp.FirstName = existingUser.FirstName
		resp.LastName = existingUser.LastName
	}

	return resp, nil
}

var errLinkExpired = errors.New("link expired")

// ClaimInvitation processes the setup link: it creates or sets up the admin
// login and marks the invitation CLAIMED. It does not activate the company. The
// request moves to ACTIVE only when it was already APPROVED by a reviewer; any
// other state is left as it is, and a suspended or deactivated company cannot be
// claimed. A repeated claim succeeds without changing anything (and never resets
// the password). The invitation row is locked, so two claims cannot both succeed.
func (s *service) ClaimInvitation(dbConn *gorm.DB, req ClaimInvitationRequest) error {
	var probe models.OnboardingInvitation
	if err := dbConn.Where("token = ?", req.Token).First(&probe).Error; err != nil {
		return errors.New("invalid or expired setup token")
	}

	var request models.OnboardingRequest
	var invite models.OnboardingInvitation
	err := dbConn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", probe.ID).First(&invite).Error; err != nil {
			return errors.New("invalid or expired setup token")
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", invite.TenantID).First(&request).Error; err != nil {
			return err
		}
		if request.State == "SUSPENDED" || request.State == "DEACTIVATED" {
			return errors.New("this company is not active; contact the platform administrator")
		}
		if invite.Status == "CLAIMED" {
			return nil // repeated claim: nothing changes
		}
		if invite.Status != "INVITED" && invite.Status != "PENDING_SIGNUP" {
			return errors.New("invalid or expired setup token")
		}
		if time.Now().After(invite.ExpiresAt) {
			return errLinkExpired
		}

		contactEmail := strings.ToLower(strings.TrimSpace(invite.Email))
		var user models.User
		userExists := tx.Where("email = ? AND tenant_id = ?", contactEmail, invite.TenantID).First(&user).Error == nil
		if strings.TrimSpace(req.Password) != "" && len(req.Password) < minPasswordLength {
			return fmt.Errorf("password must be at least %d characters", minPasswordLength)
		}

		if userExists {
			user.RoleSlug = "super_admin"
			user.IsActive = true
			if strings.TrimSpace(req.Password) != "" {
				hash, _ := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
				user.PasswordHash = string(hash)
			}
			if err := tx.Save(&user).Error; err != nil {
				return err
			}
		} else {
			// login looks a person up by email alone, so an address that already belongs to another company
			// would make this account impossible to sign in to; refuse it here instead of failing later
			var elsewhere int64
			tx.Model(&models.User{}).Where("LOWER(email) = ? AND tenant_id <> ?", contactEmail, invite.TenantID).Count(&elsewhere)
			if elsewhere > 0 {
				return errors.New("this email address already has an account with another company; ask for the setup link to be sent to a different address")
			}
			if strings.TrimSpace(req.Password) == "" {
				return errors.New("password is required to set up admin account")
			}
			hash, _ := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
			user = models.User{
				Email:        contactEmail,
				PasswordHash: string(hash),
				FirstName:    req.FirstName,
				LastName:     req.LastName,
				RoleSlug:     "super_admin",
				AccountType:  models.AccountTypeAdmin,
				IsActive:     true,
				IsVerified:   true,
			}
			user.TenantID = invite.TenantID
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
		}

		invite.Status = "CLAIMED"
		uid := user.ID
		invite.ClaimedUserID = &uid
		if err := tx.Save(&invite).Error; err != nil {
			return err
		}

		// Only a reviewer's approval activates the company; claiming does not.
		if request.State == "APPROVED" {
			request.State = "ACTIVE"
			if err := tx.Save(&request).Error; err != nil {
				return err
			}
			return syncTenantFromOnboarding(tx, request, true)
		}
		return nil
	})
	if errors.Is(err, errLinkExpired) {
		// recorded outside the rolled-back transaction, so the link really reads as expired afterwards
		dbConn.Model(&models.OnboardingInvitation{}).Where("id = ? AND status IN ?", probe.ID, []string{"INVITED", "PENDING_SIGNUP"}).Update("status", "EXPIRED")
		return errors.New("setup link has expired")
	}
	if err != nil {
		return err
	}

	s.writeAuditLog(dbConn, probe.TenantID, "CLAIM_INVITATION", "onboarding_invitations", probe.ID.String(),
		fmt.Sprintf("Primary contact claimed corporate setup link for '%s'", request.CompanyName))
	return nil
}

func (s *service) sendApprovalEmail(request models.OnboardingRequest, token string) {
	claimURL := fmt.Sprintf("%s/onboarding/claim?token=%s", s.frontendBaseURL(), token)
	_ = s.app.Email.SendEmail(
		request.ContactEmail,
		"360IQ B2B CRM: Corporate Profile Approved!",
		fmt.Sprintf(
			"Dear %s,\n\nWe are pleased to inform you that your corporate profile for '%s' has been approved!\n\nPlease complete the initial setup to activate your B2B CRM portal:\n\nSetup Administrator Login:\n%s\n\nThank you,\n360IQ Platform Team",
			request.CommercialLead, request.CompanyName, claimURL,
		),
	)
}

type mockMultipartFile struct {
	*bytes.Reader
}

func (m mockMultipartFile) Close() error {
	return nil
}
