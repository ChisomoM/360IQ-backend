package hr

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the hr module interface
type Handler interface {
	ListStaffProfiles(c echo.Context) error
	CreateStaffProfile(c echo.Context) error
	GetStaffProfile(c echo.Context) error
	GetMyStaffProfile(c echo.Context) error
	UpdateStaffProfile(c echo.Context) error
	ListLeaveRequests(c echo.Context) error
	CreateLeaveRequest(c echo.Context) error
	GetLeaveRequest(c echo.Context) error
	ApproveLeaveRequest(c echo.Context) error
	RejectLeaveRequest(c echo.Context) error
	CancelLeaveRequest(c echo.Context) error
	GetAnalytics(c echo.Context) error
	SearchUsers(c echo.Context) error
	SubmitApplication(c echo.Context) error
	ListApplications(c echo.Context) error
	GetApplication(c echo.Context) error
	ApproveApplication(c echo.Context) error
	RejectApplication(c echo.Context) error
}

// NewHandler creates a new hr handler wrapping the legacy handler
func NewHandler(legacy *handlers.HRHandler) Handler {
	return &handler{legacy: legacy}
}
