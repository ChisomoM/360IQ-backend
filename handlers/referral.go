package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type ReferralHandler struct {
	referralService *services.ReferralService
}

func NewReferralHandler(referralService *services.ReferralService) *ReferralHandler {
	return &ReferralHandler{
		referralService: referralService,
	}
}

// MyReferrals returns referrals made by the current user
// GET /api/v1/referrals/my
func (h *ReferralHandler) MyReferrals(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID"))
	}

	referrals, err := h.referralService.GetUserReferrals(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch referrals"))
	}

	return c.JSON(http.StatusOK, response.Success(referrals))
}

// MyStats returns referral statistics for the current user
// GET /api/v1/referrals/my/stats
func (h *ReferralHandler) MyStats(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID"))
	}

	stats, err := h.referralService.GetReferralStats(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch stats"))
	}

	return c.JSON(http.StatusOK, response.Success(stats))
}

// ListReferrals (Admin/Global)
func (h *ReferralHandler) ListReferrals(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	referrals, err := h.referralService.ListAll(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch referrals"))
	}
	return c.JSON(http.StatusOK, response.Success(referrals))
}

// UpdateReferralStatus (Admin)
func (h *ReferralHandler) UpdateReferralStatus(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID"))
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.referralService.UpdateStatus(tenantDB, id, body.Status); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update status"))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Status updated", nil))
}

// RequestPayout (Teacher)
func (h *ReferralHandler) RequestPayout(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID"))
	}

	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, _ := uuid.Parse(userIDStr)

	if err := h.referralService.RequestPayout(tenantDB, id, userID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to request payout (check eligibility)"))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Payout requested", nil))
}
