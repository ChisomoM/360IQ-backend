package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type DashboardHandler struct {
	dashboardService *services.DashboardService
}

// NewDashboardHandler creates a new dashboard handler
func NewDashboardHandler(ds *services.DashboardService) *DashboardHandler {
	return &DashboardHandler{
		dashboardService: ds,
	}
}

// GetCards returns cards visible to the logged-in user
// GET /api/v1/dashboard/cards
func (h *DashboardHandler) GetCards(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	// The user object is populated by RequirePermission middleware (includes Departments + Role.Permissions)
	user, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("User not found in context"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	cards, err := h.dashboardService.GetVisibleCards(db, user, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}

// GetEscalations returns documents with pending approvals exceeding a threshold
// GET /api/v1/dashboard/escalations
func (h *DashboardHandler) GetEscalations(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	// Threshold days can be provided as query parameter, default to 7
	thresholdDays := 7
	if threshold := c.QueryParam("threshold_days"); threshold != "" {
		if days, err := strconv.Atoi(threshold); err == nil && days > 0 {
			thresholdDays = days
		}
	}

	escalations, err := h.dashboardService.GetEscalations(db, tenantID, thresholdDays)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	if escalations == nil {
		escalations = []models.EscalationItem{}
	}

	return c.JSON(http.StatusOK, response.Success(escalations))
}

// UpdateCardDefinition updates an existing card definition with new permissions and settings
// PATCH /api/v1/dashboard/cards/definitions/{cardID}
func (h *DashboardHandler) UpdateCardDefinition(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	cardID := c.Param("cardID")
	if cardID == "" {
		return c.JSON(http.StatusBadRequest, response.Error("cardID parameter required"))
	}

	var req models.UpdateCardDefinitionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	card, err := h.dashboardService.UpdateCardDefinition(db, tenantID, cardID, req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(card))
}

// GetAllCardDefinitions returns all available card definitions
// GET /api/v1/dashboard/cards/definitions
func (h *DashboardHandler) GetAllCardDefinitions(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	cards, err := h.dashboardService.GetAllCardDefinitions(db, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	if cards == nil {
		cards = []models.DashboardCardDefinition{}
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}

// CreateCardDefinition creates a new dashboard card definition
// POST /api/v1/dashboard/cards/definitions
func (h *DashboardHandler) CreateCardDefinition(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	var req models.CreateCardDefinitionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Validate required fields
	if req.Title == "" {
		return c.JSON(http.StatusBadRequest, response.Error("title is required"))
	}
	if req.CardType == "" {
		return c.JSON(http.StatusBadRequest, response.Error("card_type is required"))
	}
	if req.LayoutZone == "" {
		return c.JSON(http.StatusBadRequest, response.Error("layout_zone is required"))
	}

	card, err := h.dashboardService.CreateCardDefinition(db, tenantID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.Success(card))
}

// GetCardsGroupedByZone returns visible cards grouped by layout zone
// GET /api/v1/dashboard/cards/grouped
func (h *DashboardHandler) GetCardsGroupedByZone(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	user, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("User not found in context"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	cards, err := h.dashboardService.GetVisibleCardsGroupedByZone(db, user, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}
