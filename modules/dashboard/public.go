package dashboard

import (
	"github.com/labstack/echo/v4"
)

// Handler defines the dashboard module interface
type Handler interface {
	GetCards(c echo.Context) error
	GetEscalations(c echo.Context) error
	UpdateCardDefinition(c echo.Context) error
	GetAllCardDefinitions(c echo.Context) error
	CreateCardDefinition(c echo.Context) error
	GetCardsGroupedByZone(c echo.Context) error
}

// NewHandler creates a new dashboard handler with its service
func NewHandler(service *Service) Handler {
	return &handler{service: service}
}
