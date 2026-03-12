package handlers

import (
	"backend/models"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type PaymentHandler struct {
	paymentService *services.PaymentService
}

func NewPaymentHandler(paymentService *services.PaymentService) *PaymentHandler {
	return &PaymentHandler{paymentService: paymentService}
}

// CreatePayment handles POST /api/v1/payments
func (h *PaymentHandler) CreatePayment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userID := c.Get("user_id").(uuid.UUID)

	var req models.Payment
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid input"})
	}

	req.UserID = userID
	// Validate amount > 0, etc.

	payment, err := h.paymentService.CreatePayment(tenantDB, &req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusCreated, payment)
}

// VerifyPayment handles PUT /api/v1/payments/:id/verify
func (h *PaymentHandler) VerifyPayment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	adminID := c.Get("user_id").(uuid.UUID)
	paymentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid payment ID"})
	}

	payment, err := h.paymentService.VerifyPayment(tenantDB, paymentID, adminID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, payment)
}

// RejectPayment handles PUT /api/v1/payments/:id/reject
func (h *PaymentHandler) RejectPayment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	adminID := c.Get("user_id").(uuid.UUID)
	paymentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid payment ID"})
	}

	var req struct {
		Reason string `json:"reason"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid input"})
	}

	payment, err := h.paymentService.RejectPayment(tenantDB, paymentID, req.Reason, adminID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, payment)
}

// ListPayments handles GET /api/v1/payments
func (h *PaymentHandler) ListPayments(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	status := c.QueryParam("status")
	studentID := c.QueryParam("student_id")

	payments, err := h.paymentService.ListPayments(tenantDB, status, studentID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, payments)
}

// GetPayment handles GET /api/v1/payments/:id
func (h *PaymentHandler) GetPayment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	paymentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid payment ID"})
	}

	payment, err := h.paymentService.GetPayment(tenantDB, paymentID)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "Payment not found"})
	}

	return c.JSON(http.StatusOK, payment)
}
