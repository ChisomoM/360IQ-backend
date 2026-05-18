package maker_checker

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the maker_checker module interface
type Handler interface {
	GetActionCodes(c echo.Context) error
	CreateRule(c echo.Context) error
	GetRules(c echo.Context) error
	GetRuleByID(c echo.Context) error
	UpdateRule(c echo.Context) error
	ToggleRule(c echo.Context) error
	DeleteRule(c echo.Context) error
	CreateRequest(c echo.Context) error
	GetRequests(c echo.Context) error
	GetRequestByID(c echo.Context) error
	ApproveRequest(c echo.Context) error
	RejectRequest(c echo.Context) error
	ExecuteRequest(c echo.Context) error
}

// NewHandler creates a new maker_checker handler wrapping the legacy handler
func NewHandler(legacy *handlers.MakerCheckerHandler) Handler {
	return &handler{legacy: legacy}
}
