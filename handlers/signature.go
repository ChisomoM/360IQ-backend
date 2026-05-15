package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type SignatureHandler struct {
	signatureService *services.SignatureService
}

func NewSignatureHandler(signatureService *services.SignatureService) *SignatureHandler {
	return &SignatureHandler{signatureService: signatureService}
}

// RequestSignature creates a signature request for a document.
// POST /api/v1/signatures/request
func (h *SignatureHandler) RequestSignature(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	requesterIDStr, _ := c.Get("user_id").(string)
	requesterID, err := uuid.Parse(requesterIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	var body struct {
		DocumentID    string  `json:"document_id"`
		SignerID      string  `json:"signer_id"`
		Message       string  `json:"message"`
		ExpiryDays    int     `json:"expiry_days"` // 0 = no expiry
		SignOrder     int     `json:"sign_order"`
		SignaturePage int     `json:"signature_page"`
		SignatureX    float64 `json:"signature_x"`
		SignatureY    float64 `json:"signature_y"`
		SignatureW    float64 `json:"signature_w"`
		SignatureH    float64 `json:"signature_h"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	documentID, err := uuid.Parse(body.DocumentID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document_id"))
	}
	signerID, err := uuid.Parse(body.SignerID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid signer_id"))
	}

	var expiresAt *time.Time
	if body.ExpiryDays > 0 {
		t := time.Now().AddDate(0, 0, body.ExpiryDays)
		expiresAt = &t
	}

	tenantIDStr, _ := c.Get("tenantID").(string)

	reqParams := services.RequestParams{
		TenantID:      tenantIDStr,
		Message:       body.Message,
		ExpiresAt:     expiresAt,
		SignOrder:     body.SignOrder,
		SignaturePage: body.SignaturePage,
		SignatureX:    body.SignatureX,
		SignatureY:    body.SignatureY,
		SignatureW:    body.SignatureW,
		SignatureH:    body.SignatureH,
	}

	req, err := h.signatureService.RequestSignature(tenantDB, documentID, requesterID, signerID, reqParams)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Signature request sent", req))
}

// Sign records the authenticated user signing the document.
// POST /api/v1/signatures/:id/sign
func (h *SignatureHandler) Sign(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	requestID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid signature request ID"))
	}

	signerIDStr, _ := c.Get("user_id").(string)
	signerID, err := uuid.Parse(signerIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	var body struct {
		SignedVersionID string `json:"signed_version_id"`
	}
	_ = c.Bind(&body)

	params := services.SignParams{}
	if body.SignedVersionID != "" {
		if vid, parseErr := uuid.Parse(body.SignedVersionID); parseErr == nil {
			params.SignedVersionID = &vid
		}
	}

	req, err := h.signatureService.Sign(tenantDB, requestID, signerID, params)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Document signed successfully", req))
}

// Decline records the authenticated user declining to sign.
// POST /api/v1/signatures/:id/decline
func (h *SignatureHandler) Decline(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	requestID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid signature request ID"))
	}

	signerIDStr, _ := c.Get("user_id").(string)
	signerID, err := uuid.Parse(signerIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	var body struct {
		Note string `json:"note"`
	}
	_ = c.Bind(&body)

	req, err := h.signatureService.Decline(tenantDB, requestID, signerID, body.Note)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Signature request declined", req))
}

// MyRequests returns all pending signature requests for the current user.
// GET /api/v1/signatures/my
func (h *SignatureHandler) MyRequests(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	signerIDStr, _ := c.Get("user_id").(string)
	signerID, err := uuid.Parse(signerIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	reqs, err := h.signatureService.GetRequestsForSigner(tenantDB, signerID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch signature requests"))
	}

	return c.JSON(http.StatusOK, response.Success(reqs))
}

// DocumentRequests returns all signature requests on a specific document.
// GET /api/v1/signatures/document/:docId
func (h *SignatureHandler) DocumentRequests(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	docID, err := uuid.Parse(c.Param("docId"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	reqs, err := h.signatureService.GetRequestsForDocument(tenantDB, docID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch signature requests"))
	}

	return c.JSON(http.StatusOK, response.Success(reqs))
}
