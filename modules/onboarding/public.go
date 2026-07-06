package onboarding

import (
	"backend/global"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service defines the interface for B2B corporate client onboarding business logic.
type Service interface {
	// Self-service flow
	Submit(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error)
	UpdateDraft(db *gorm.DB, tenantID string, req SubmitRequest) (*OnboardingResponse, error)
	UploadDocument(db *gorm.DB, tenantID string, docType string, filename string, size int64, fileData []byte) (*DocumentDTO, error)
	GetStatus(db *gorm.DB, tenantID string) (*OnboardingResponse, error)
	GetTimeline(db *gorm.DB, tenantID string) ([]TimelineEvent, error)
	GetDocumentBytes(db *gorm.DB, bucket, object, tenantID string, adminAccess bool) ([]byte, error)

	// Admin review flow (ControlHub)
	AdminList(db *gorm.DB, stateFilter, listScope string, page int, pageSize int) ([]OnboardingResponse, int64, error)
	InitiateOnboarding(db *gorm.DB, companyName string, contactEmail string) (*OnboardingResponse, error)
	AdminGet(db *gorm.DB, requestID string) (*OnboardingResponse, error)
	AdminTransition(db *gorm.DB, requestID string, adminUserID string, req AdminTransitionRequest) (*OnboardingResponse, error)
	AdminVerifyDocument(db *gorm.DB, documentID string, adminUserID string, req VerifyDocumentRequest) (*DocumentDTO, error)
	AdminResendInvitation(db *gorm.DB, requestID string, adminUserID string, req ResendInvitationRequest) error
	AdminGetTimeline(db *gorm.DB, requestID string) ([]TimelineEvent, error)
	AdminExport(db *gorm.DB, stateFilter string) ([]byte, error)

	// Invitation claim
	PreviewInvitation(db *gorm.DB, token string) (*InvitationPreviewResponse, error)
	ClaimInvitation(db *gorm.DB, req ClaimInvitationRequest) error
	LatestDebug(db *gorm.DB) (*InvitationPreviewResponse, error)
}

// Handler defines the interface for HTTP handlers.
type Handler interface {
	// Self-service endpoints
	Submit(c echo.Context) error
	UpdateDraft(c echo.Context) error
	UploadDocument(c echo.Context) error
	GetStatus(c echo.Context) error
	GetTimeline(c echo.Context) error
	DownloadDocument(c echo.Context) error

	// ControlHub admin endpoints
	AdminList(c echo.Context) error
	InitiateOnboarding(c echo.Context) error
	AdminGet(c echo.Context) error
	AdminTransition(c echo.Context) error
	AdminVerifyDocument(c echo.Context) error
	AdminResendInvitation(c echo.Context) error
	AdminGetTimeline(c echo.Context) error
	AdminExport(c echo.Context) error
	AdminDownloadDocument(c echo.Context) error

	// Public invitation claim endpoints
	PreviewInvitation(c echo.Context) error
	ClaimInvitation(c echo.Context) error
	LatestDebug(c echo.Context) error
}

// NewService instantiates a new onboarding service implementation.
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler instantiates a new onboarding HTTP handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
