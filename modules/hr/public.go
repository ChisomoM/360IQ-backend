// Package hr is the HR module: staff profiles, leave requests, staff
// applications, HR analytics and user search. Every query names the caller's
// tenant and every create sets it from the request, never from the body.
package hr

import (
	"github.com/labstack/echo/v4"
)

// Handler serves /hr. Route middleware checks the hr.* permissions.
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

// NewHandler returns the HR HTTP handler.
func NewHandler() Handler { return &handler{} }
