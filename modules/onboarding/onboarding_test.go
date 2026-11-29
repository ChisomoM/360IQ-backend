package onboarding

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// TestValidateTransition verifies that the corporate onboarding state machine
// enforces valid transitions and rejects invalid ones.
func TestValidateTransition(t *testing.T) {
	tests := []struct {
		name    string
		curr    string
		next    string
		wantErr bool
	}{
		// Valid transitions
		{name: "REGISTERED can submit", curr: "REGISTERED", next: "SUBMITTED", wantErr: false},
		{name: "REGISTERED can be dismissed by admin", curr: "REGISTERED", next: "DEACTIVATED", wantErr: false},
		{name: "SUBMITTED can go under review", curr: "SUBMITTED", next: "UNDER_REVIEW", wantErr: false},
		{name: "SUBMITTED can request info", curr: "SUBMITTED", next: "INFO_REQUESTED", wantErr: false},
		{name: "SUBMITTED can be approved directly", curr: "SUBMITTED", next: "APPROVED", wantErr: false},
		{name: "SUBMITTED can be rejected", curr: "SUBMITTED", next: "REJECTED", wantErr: false},
		{name: "UNDER_REVIEW can be approved", curr: "UNDER_REVIEW", next: "APPROVED", wantErr: false},
		{name: "UNDER_REVIEW can be rejected", curr: "UNDER_REVIEW", next: "REJECTED", wantErr: false},
		{name: "UNDER_REVIEW can request info", curr: "UNDER_REVIEW", next: "INFO_REQUESTED", wantErr: false},
		{name: "INFO_REQUESTED can resubmit", curr: "INFO_REQUESTED", next: "SUBMITTED", wantErr: false},
		{name: "APPROVED can activate", curr: "APPROVED", next: "ACTIVE", wantErr: false},
		{name: "REJECTED can reapply", curr: "REJECTED", next: "SUBMITTED", wantErr: false},
		{name: "ACTIVE can be suspended", curr: "ACTIVE", next: "SUSPENDED", wantErr: false},
		{name: "ACTIVE can be deactivated", curr: "ACTIVE", next: "DEACTIVATED", wantErr: false},
		{name: "SUSPENDED can be reactivated", curr: "SUSPENDED", next: "ACTIVE", wantErr: false},

		// Invalid transitions
		{name: "REGISTERED cannot be approved directly", curr: "REGISTERED", next: "APPROVED", wantErr: true},
		{name: "REGISTERED cannot go under review", curr: "REGISTERED", next: "UNDER_REVIEW", wantErr: true},
		{name: "APPROVED cannot revert to REGISTERED", curr: "APPROVED", next: "REGISTERED", wantErr: true},
		{name: "ACTIVE cannot resubmit", curr: "ACTIVE", next: "SUBMITTED", wantErr: true},
		{name: "INFO_REQUESTED cannot skip to APPROVED", curr: "INFO_REQUESTED", next: "APPROVED", wantErr: true},
		{name: "INFO_REQUESTED cannot be rejected directly", curr: "INFO_REQUESTED", next: "REJECTED", wantErr: true},
		{name: "REJECTED cannot skip to APPROVED", curr: "REJECTED", next: "APPROVED", wantErr: true},
		{name: "REJECTED cannot go under review directly", curr: "REJECTED", next: "UNDER_REVIEW", wantErr: true},
		{name: "UNDER_REVIEW cannot revert to REGISTERED", curr: "UNDER_REVIEW", next: "REGISTERED", wantErr: true},
		{name: "UNDER_REVIEW cannot activate directly", curr: "UNDER_REVIEW", next: "ACTIVE", wantErr: true},
		{name: "DEACTIVATED has no valid transitions", curr: "DEACTIVATED", next: "ACTIVE", wantErr: true},
		{name: "SUSPENDED cannot be rejected", curr: "SUSPENDED", next: "REJECTED", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTransition(tt.curr, tt.next)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateTransition(%q -> %q): got error = %v, wantErr = %v", tt.curr, tt.next, err, tt.wantErr)
			}
		})
	}
}

// TestAllowedDocTypes verifies that the document whitelist accepts B2B CRM compliance document types.
func TestAllowedDocTypes(t *testing.T) {
	validTypes := []string{
		"certificate_of_incorporation",
		"tax_clearance_certificate",
		"data_protection_policy",
		"standard_nda",
		"standard_contract_template",
		"company_profile",
		"other",
	}

	for _, dt := range validTypes {
		if !allowedDocTypes[dt] {
			t.Errorf("expected document type %q to be allowed but it was not", dt)
		}
	}

	invalidTypes := []string{
		"passport",
		"hpcz_license",   // healthcare specific
		"land_deed",      // farming specific
		"random_doc",
		"",
	}

	for _, dt := range invalidTypes {
		if allowedDocTypes[dt] {
			t.Errorf("expected document type %q to be rejected but it was allowed", dt)
		}
	}
}

// --- Mock Service implementation for Handler Testing ---

type mockService struct {
	SubmitFunc                func(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error)
	UpdateDraftFunc           func(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error)
	UploadDocumentFunc        func(db *gorm.DB, tenantID string, docType string, filename string, size int64, fileData []byte) (*DocumentDTO, error)
	GetStatusFunc             func(db *gorm.DB, tenantID string) (*OnboardingResponse, error)
	GetTimelineFunc           func(db *gorm.DB, tenantID string) ([]TimelineEvent, error)
	GetDocumentBytesFunc      func(db *gorm.DB, bucket, object, tenantID string, adminAccess bool) ([]byte, error)
	AdminListFunc             func(db *gorm.DB, stateFilter, listScope string, page int, pageSize int) ([]OnboardingResponse, int64, error)
	AdminGetFunc              func(db *gorm.DB, requestID string) (*OnboardingResponse, error)
	AdminTransitionFunc       func(db *gorm.DB, requestID string, adminUserID string, req AdminTransitionRequest) (*OnboardingResponse, error)
	AdminVerifyDocumentFunc   func(db *gorm.DB, documentID string, adminUserID string, req VerifyDocumentRequest) (*DocumentDTO, error)
	AdminResendInvitationFunc func(db *gorm.DB, requestID string, adminUserID string, req ResendInvitationRequest) error
	AdminGetTimelineFunc      func(db *gorm.DB, requestID string) ([]TimelineEvent, error)
	AdminExportFunc           func(db *gorm.DB, stateFilter string) ([]byte, error)
	PreviewInvitationFunc     func(db *gorm.DB, token string) (*InvitationPreviewResponse, error)
	ClaimInvitationFunc       func(db *gorm.DB, req ClaimInvitationRequest) error
}

func (m *mockService) Submit(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error) {
	if m.SubmitFunc != nil {
		return m.SubmitFunc(db, tenantID, req)
	}
	return nil, nil
}

func (m *mockService) UpdateDraft(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error) {
	if m.UpdateDraftFunc != nil {
		return m.UpdateDraftFunc(db, tenantID, req)
	}
	return nil, nil
}

func (m *mockService) UploadDocument(db *gorm.DB, tenantID string, docType string, filename string, size int64, fileData []byte) (*DocumentDTO, error) {
	if m.UploadDocumentFunc != nil {
		return m.UploadDocumentFunc(db, tenantID, docType, filename, size, fileData)
	}
	return nil, nil
}

func (m *mockService) GetStatus(db *gorm.DB, tenantID string) (*OnboardingResponse, error) {
	if m.GetStatusFunc != nil {
		return m.GetStatusFunc(db, tenantID)
	}
	return nil, nil
}

func (m *mockService) GetTimeline(db *gorm.DB, tenantID string) ([]TimelineEvent, error) {
	if m.GetTimelineFunc != nil {
		return m.GetTimelineFunc(db, tenantID)
	}
	return nil, nil
}

func (m *mockService) GetDocumentBytes(db *gorm.DB, bucket, object, tenantID string, adminAccess bool) ([]byte, error) {
	if m.GetDocumentBytesFunc != nil {
		return m.GetDocumentBytesFunc(db, bucket, object, tenantID, adminAccess)
	}
	return nil, nil
}

func (m *mockService) AdminList(db *gorm.DB, stateFilter, listScope string, page int, pageSize int) ([]OnboardingResponse, int64, error) {
	if m.AdminListFunc != nil {
		return m.AdminListFunc(db, stateFilter, listScope, page, pageSize)
	}
	return nil, 0, nil
}

func (m *mockService) AdminGet(db *gorm.DB, requestID string) (*OnboardingResponse, error) {
	if m.AdminGetFunc != nil {
		return m.AdminGetFunc(db, requestID)
	}
	return nil, nil
}

func (m *mockService) AdminTransition(db *gorm.DB, requestID string, adminUserID string, req AdminTransitionRequest) (*OnboardingResponse, error) {
	if m.AdminTransitionFunc != nil {
		return m.AdminTransitionFunc(db, requestID, adminUserID, req)
	}
	return nil, nil
}

func (m *mockService) AdminVerifyDocument(db *gorm.DB, documentID string, adminUserID string, req VerifyDocumentRequest) (*DocumentDTO, error) {
	if m.AdminVerifyDocumentFunc != nil {
		return m.AdminVerifyDocumentFunc(db, documentID, adminUserID, req)
	}
	return nil, nil
}

func (m *mockService) AdminResendInvitation(db *gorm.DB, requestID string, adminUserID string, req ResendInvitationRequest) error {
	if m.AdminResendInvitationFunc != nil {
		return m.AdminResendInvitationFunc(db, requestID, adminUserID, req)
	}
	return nil
}

func (m *mockService) AdminGetTimeline(db *gorm.DB, requestID string) ([]TimelineEvent, error) {
	if m.AdminGetTimelineFunc != nil {
		return m.AdminGetTimelineFunc(db, requestID)
	}
	return nil, nil
}

func (m *mockService) AdminExport(db *gorm.DB, stateFilter string) ([]byte, error) {
	if m.AdminExportFunc != nil {
		return m.AdminExportFunc(db, stateFilter)
	}
	return nil, nil
}

func (m *mockService) PreviewInvitation(db *gorm.DB, token string) (*InvitationPreviewResponse, error) {
	if m.PreviewInvitationFunc != nil {
		return m.PreviewInvitationFunc(db, token)
	}
	return &InvitationPreviewResponse{}, nil
}

func (m *mockService) ClaimInvitation(db *gorm.DB, req ClaimInvitationRequest) error {
	if m.ClaimInvitationFunc != nil {
		return m.ClaimInvitationFunc(db, req)
	}
	return nil
}

// --- Handler Tests ---

func TestSubmitHandler(t *testing.T) {
	e := echo.New()
	reqBody := `{"company_name":"Test Corp","company_type":"enterprise","registration_number":"REG123","location":"Lusaka","district":"Lusaka","province":"Lusaka","contact_email":"test@example.com","contact_phone":"0977123456","commercial_lead":"CEO John"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/submit", strings.NewReader(reqBody))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set("tenantID", "test-tenant-id")

	// Pre-load scoped DB into context
	var dummyDB *gorm.DB
	c.Set("db", dummyDB)

	mockSvc := &mockService{
		SubmitFunc: func(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error) {
			if tenantID != "test-tenant-id" {
				t.Errorf("expected tenant_id 'test-tenant-id', got '%s'", tenantID)
			}
			return &OnboardingResponse{
				CompanyName: req.CompanyName,
				State:       "SUBMITTED",
			}, nil
		},
	}

	h := NewHandler(mockSvc)
	h.(*handler).authorize = nil // the mock tests have no database
	if err := h.Submit(c); err != nil {
		t.Fatalf("handler returned error: %v", err)
	}

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp["status"].(float64) != 0 {
		t.Errorf("expected status 0, got %v", resp["status"])
	}
}

func TestAdminVerifyDocumentHandler(t *testing.T) {
	e := echo.New()
	docID := uuid.New().String()
	reqBody := `{"status":"VERIFIED","reason":"Perfect match"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/controlhub/admin/onboarding/documents/"+docID+"/verify", strings.NewReader(reqBody))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(docID)
	c.Set("user_id", "admin-user-id")

	var dummyDB *gorm.DB
	c.Set("db", dummyDB)

	mockSvc := &mockService{
		AdminVerifyDocumentFunc: func(db *gorm.DB, documentID, adminUserID string, req VerifyDocumentRequest) (*DocumentDTO, error) {
			if documentID != docID {
				t.Errorf("expected documentID '%s', got '%s'", docID, documentID)
			}
			if adminUserID != "admin-user-id" {
				t.Errorf("expected adminUserID 'admin-user-id', got '%s'", adminUserID)
			}
			return &DocumentDTO{
				ID:                 documentID,
				VerificationStatus: req.Status,
			}, nil
		},
	}

	h := NewHandler(mockSvc)
	h.(*handler).authorize = nil // the mock tests have no database
	if err := h.AdminVerifyDocument(c); err != nil {
		t.Fatalf("handler returned error: %v", err)
	}

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}
}

func TestClaimInvitationHandler(t *testing.T) {
	e := echo.New()
	reqBody := `{"token":"claim-token-123","password":"password123","first_name":"Grace","last_name":"Mwale"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/invitations/claim", strings.NewReader(reqBody))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	var dummyDB *gorm.DB

	mockSvc := &mockService{
		ClaimInvitationFunc: func(db *gorm.DB, req ClaimInvitationRequest) error {
			if req.Token != "claim-token-123" {
				t.Errorf("expected token 'claim-token-123', got '%s'", req.Token)
			}
			return nil
		},
	}

	h := &handler{service: mockSvc, rootDB: func() *gorm.DB { return dummyDB }}
	if err := h.ClaimInvitation(c); err != nil {
		t.Fatalf("handler returned error: %v", err)
	}

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}
}

func (m *mockService) InitiateOnboarding(db *gorm.DB, companyName string, contactEmail string) (*OnboardingResponse, error) {
	return nil, nil
}

// DOCS: uploaded documents are only ever sent as attachments, never rendered.
func TestSendDocumentIsASafeAttachment(t *testing.T) {
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
	if err := sendDocument(c, "tenant/evil\"<script>.html", []byte("<script>alert(1)</script>")); err != nil {
		t.Fatal(err)
	}
	h := rec.Header()
	if h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") || h.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("unsafe headers: %v", h)
	}
	if strings.ContainsAny(h.Get("Content-Disposition"), "<>") {
		t.Errorf("the file name must be sanitised: %s", h.Get("Content-Disposition"))
	}
}
