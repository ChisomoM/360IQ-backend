package maker_checker

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.MakerCheckerHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) GetActionCodes(c echo.Context) error {
	return h.legacy.GetActionCodes(c)
}

func (h *handler) CreateRule(c echo.Context) error {
	return h.legacy.CreateRule(c)
}

func (h *handler) GetRules(c echo.Context) error {
	return h.legacy.GetRules(c)
}

func (h *handler) GetRuleByID(c echo.Context) error {
	return h.legacy.GetRuleByID(c)
}

func (h *handler) UpdateRule(c echo.Context) error {
	return h.legacy.UpdateRule(c)
}

func (h *handler) ToggleRule(c echo.Context) error {
	return h.legacy.ToggleRule(c)
}

func (h *handler) DeleteRule(c echo.Context) error {
	return h.legacy.DeleteRule(c)
}

func (h *handler) CreateRequest(c echo.Context) error {
	return h.legacy.CreateRequest(c)
}

func (h *handler) GetRequests(c echo.Context) error {
	return h.legacy.GetRequests(c)
}

func (h *handler) GetRequestByID(c echo.Context) error {
	return h.legacy.GetRequestByID(c)
}

func (h *handler) ApproveRequest(c echo.Context) error {
	return h.legacy.ApproveRequest(c)
}

func (h *handler) RejectRequest(c echo.Context) error {
	return h.legacy.RejectRequest(c)
}

func (h *handler) ExecuteRequest(c echo.Context) error {
	return h.legacy.ExecuteRequest(c)
}
