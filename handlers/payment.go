package handlers

import (
	"backend/models"
	"backend/pkg/response"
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
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	payment := new(models.Payment)
	if err := c.Bind(payment); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid input"))
	}

	recordedByIDStr, ok := c.Get("user_id").(string)
	if ok {
		recordedByID, _ := uuid.Parse(recordedByIDStr)
		payment.RecordedByID = recordedByID
	}

	if err := h.paymentService.CreatePayment(tenantDB, payment); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to record payment"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Payment recorded successfully", payment))
}

// ListPayments handles GET /api/v1/payments
func (h *PaymentHandler) ListPayments(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	payments, err := h.paymentService.ListPayments(tenantDB, 50)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch payments"))
	}

	return c.JSON(http.StatusOK, response.Success(payments))
}
