package onboarding

import (
	"backend/models"
	"backend/pkg/response"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct {
	service Service
	// rootDB returns the unscoped connection used by public routes.
	rootDB func() *gorm.DB
	// authorize decides who may drive the client onboarding; nil allows everyone (unit tests with a mock service)
	authorize func(c echo.Context, db *gorm.DB, tenantID string) bool
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// tenantAdminOnly lets only the company's administrator (its super_admin, which is who claims
// the setup link) drive the onboarding: any other user of the tenant, such as someone who
// registered with the tenant id, must not edit what the reviewers will approve or read it.
func tenantAdminOnly(c echo.Context, dbConn *gorm.DB, tenantID string) bool {
	// once the company is active the onboarding record is no longer being decided
	var state string
	dbConn.Session(&gorm.Session{NewDB: true}).Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenantID).Select("state").Scan(&state)
	if state == "ACTIVE" {
		return true
	}
	uid, _ := c.Get("user_id").(string)
	var n int64
	dbConn.Session(&gorm.Session{NewDB: true}).Model(&models.User{}).
		Where("id::text = ? AND tenant_id = ? AND role_slug = ? AND is_active", uid, tenantID, "super_admin").Count(&n)
	if n == 0 {
		_ = c.JSON(http.StatusForbidden, response.Error("Only the company administrator can do this"))
		return false
	}
	return true
}

func (h *handler) Submit(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}

	var req SubmitRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	dto, err := h.service.Submit(dbConn, tenantID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Onboarding details submitted successfully", dto))
}

func (h *handler) UpdateDraft(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}

	var req SubmitRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	dto, err := h.service.UpdateDraft(dbConn, tenantID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Onboarding draft saved", dto))
}

func (h *handler) UploadDocument(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}

	docType := c.FormValue("document_type")
	if docType == "" {
		return c.JSON(http.StatusBadRequest, response.Error("document_type field is required"))
	}

	file, header, err := c.Request().FormFile("file")
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("file upload is missing"))
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to read upload stream"))
	}

	dto, err := h.service.UploadDocument(dbConn, tenantID, docType, header.Filename, header.Size, fileBytes)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Compliance document uploaded successfully", dto))
}

func (h *handler) GetStatus(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}

	dto, err := h.service.GetStatus(dbConn, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to retrieve onboarding status"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

func (h *handler) GetTimeline(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}

	timeline, err := h.service.GetTimeline(dbConn, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to load onboarding activity history"))
	}

	return c.JSON(http.StatusOK, response.Success(timeline))
}

func (h *handler) DownloadDocument(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	if h.authorize != nil && !h.authorize(c, dbConn, tenantID) {
		return nil
	}
	bucket := c.QueryParam("bucket")
	object := c.QueryParam("object")

	data, err := h.service.GetDocumentBytes(dbConn, bucket, object, tenantID, false)
	if err != nil {
		return c.JSON(http.StatusForbidden, response.Error(err.Error()))
	}

	return sendDocument(c, object, data)
}

func (h *handler) AdminList(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	stateFilter := c.QueryParam("state")
	scope := c.QueryParam("scope")

	page, _ := strconv.Atoi(c.QueryParam("page"))
	pageSize, _ := strconv.Atoi(c.QueryParam("page_size"))

	list, total, err := h.service.AdminList(dbConn, stateFilter, scope, page, pageSize)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list onboarding requests"))
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":    0,
		"message":   "success",
		"data":      list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *handler) InitiateOnboarding(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)

	var req struct {
		CompanyName  string `json:"company_name"`
		ContactEmail string `json:"contact_email"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid initiation payload"))
	}

	if strings.TrimSpace(req.CompanyName) == "" || strings.TrimSpace(req.ContactEmail) == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Company name and contact email are required"))
	}

	res, err := h.service.InitiateOnboarding(dbConn, req.CompanyName, req.ContactEmail)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.Success(res))
}

func (h *handler) AdminGet(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	dto, err := h.service.AdminGet(dbConn, id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Onboarding request not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to retrieve onboarding request details"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

func (h *handler) AdminTransition(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	requestID := c.Param("id")
	adminUserID := c.Get("user_id").(string)

	var req AdminTransitionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid transition payload"))
	}

	dto, err := h.service.AdminTransition(dbConn, requestID, adminUserID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Onboarding state updated", dto))
}

func (h *handler) AdminVerifyDocument(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	documentID := c.Param("id")
	adminUserID := c.Get("user_id").(string)

	var req VerifyDocumentRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid verification payload"))
	}

	dto, err := h.service.AdminVerifyDocument(dbConn, documentID, adminUserID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Compliance document reviewed", dto))
}

func (h *handler) AdminResendInvitation(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	requestID := c.Param("id")
	adminUserID := c.Get("user_id").(string)

	var req ResendInvitationRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid resend invitation payload"))
	}

	err := h.service.AdminResendInvitation(dbConn, requestID, adminUserID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Setup invitation link sent successfully", nil))
}

func (h *handler) AdminGetTimeline(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	timeline, err := h.service.AdminGetTimeline(dbConn, id)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to retrieve onboarding history"))
	}

	return c.JSON(http.StatusOK, response.Success(timeline))
}

func (h *handler) AdminExport(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	stateFilter := c.QueryParam("state")

	data, err := h.service.AdminExport(dbConn, stateFilter)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to compile CSV export"))
	}

	c.Response().Header().Set(echo.HeaderContentDisposition, "attachment; filename=onboarding_export.csv")
	return c.Blob(http.StatusOK, "text/csv", data)
}

func (h *handler) AdminDownloadDocument(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	bucket := c.QueryParam("bucket")
	object := c.QueryParam("object")

	data, err := h.service.GetDocumentBytes(dbConn, bucket, object, "", true)
	if err != nil {
		return c.JSON(http.StatusForbidden, response.Error(err.Error()))
	}

	return sendDocument(c, object, data)
}

// PreviewInvitation runs on a public route: no JWT or TenantMiddleware, so the
// context has no scoped "db". The invitation token itself scopes the lookup.
func (h *handler) PreviewInvitation(c echo.Context) error {
	dbConn := h.rootDB()
	token := c.QueryParam("token")

	dto, err := h.service.PreviewInvitation(dbConn, token)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid or expired invitation token"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

// ClaimInvitation runs on a public route: no JWT or TenantMiddleware, so the
// context has no scoped "db". The invitation token itself scopes the claim.
func (h *handler) ClaimInvitation(c echo.Context) error {
	dbConn := h.rootDB()

	var req ClaimInvitationRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid claim payload"))
	}

	err := h.service.ClaimInvitation(dbConn, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Account claimed and configured successfully", nil))
}

// sendDocument serves an uploaded company document as a download only: it is never rendered by the
// browser, so a hostile file cannot run in the application's origin.
func sendDocument(c echo.Context, object string, data []byte) error {
	name := object
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '<' || r == '>' || r == ';' || r == '"' || r == '\\' || r == '/' || r > 126 {
			return '_'
		}
		return r
	}, name)
	h := c.Response().Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	return c.Blob(http.StatusOK, "application/octet-stream", data)
}
