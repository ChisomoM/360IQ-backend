package onboarding

import (
	"backend/db"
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
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

func (h *handler) Submit(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)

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

	dto, err := h.service.GetStatus(dbConn, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to retrieve onboarding status"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

func (h *handler) GetTimeline(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)

	timeline, err := h.service.GetTimeline(dbConn, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to load onboarding activity history"))
	}

	return c.JSON(http.StatusOK, response.Success(timeline))
}

func (h *handler) DownloadDocument(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	bucket := c.QueryParam("bucket")
	object := c.QueryParam("object")

	data, err := h.service.GetDocumentBytes(dbConn, bucket, object, tenantID, false)
	if err != nil {
		return c.JSON(http.StatusForbidden, response.Error(err.Error()))
	}

	return c.Blob(http.StatusOK, "application/octet-stream", data)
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

	return c.Blob(http.StatusOK, "application/octet-stream", data)
}

// PreviewInvitation runs on a public route: no JWT or TenantMiddleware, so the
// context has no scoped "db". The invitation token itself scopes the lookup.
func (h *handler) PreviewInvitation(c echo.Context) error {
	dbConn := db.GetDB()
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
	dbConn := db.GetDB()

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

func (h *handler) LatestDebug(c echo.Context) error {
	dbConn := db.GetDB()

	dto, err := h.service.LatestDebug(dbConn)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}
