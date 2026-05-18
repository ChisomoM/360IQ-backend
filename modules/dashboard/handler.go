package dashboard

import (
	"backend/models"
	"backend/pkg/response"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct {
	service *Service
}

var _ Handler = (*handler)(nil)

func (h *handler) GetCards(c echo.Context) error {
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

	cards, err := h.service.GetVisibleCards(db, user, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}

func (h *handler) GetEscalations(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	thresholdDays := 7
	if threshold := c.QueryParam("threshold_days"); threshold != "" {
		if days, err := strconv.Atoi(threshold); err == nil && days > 0 {
			thresholdDays = days
		}
	}

	escalations, err := h.service.GetEscalations(db, tenantID, thresholdDays)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	if escalations == nil {
		escalations = []models.EscalationItem{}
	}

	return c.JSON(http.StatusOK, response.Success(escalations))
}

func (h *handler) UpdateCardDefinition(c echo.Context) error {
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

	card, err := h.service.UpdateCardDefinition(db, tenantID, cardID, req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(card))
}

func (h *handler) GetAllCardDefinitions(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, ok := c.Get("tenantID").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant ID not found in context"))
	}

	cards, err := h.service.GetAllCardDefinitions(db, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	if cards == nil {
		cards = []models.DashboardCardDefinition{}
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}

func (h *handler) CreateCardDefinition(c echo.Context) error {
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

	card, err := h.service.CreateCardDefinition(db, tenantID, req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.Success(card))
}

func (h *handler) GetCardsGroupedByZone(c echo.Context) error {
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

	cards, err := h.service.GetCardsGroupedByZone(db, user, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(cards))
}
