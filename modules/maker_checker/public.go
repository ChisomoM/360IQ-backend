// Package maker_checker is the maker-checker module: rules that say which
// actions need approval, requests for those actions, and the approvals and
// rejections on them. Every query names the caller's tenant and every create
// sets it from the request, never from the body.
package maker_checker

import (
	"github.com/labstack/echo/v4"
)

// Handler serves /admin/maker-checker and /maker-checker. Route middleware
// checks the maker_checker.* permissions.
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

// NewHandler returns the maker-checker HTTP handler.
func NewHandler() Handler { return &handler{} }
