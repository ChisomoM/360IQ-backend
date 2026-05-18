package hr

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.HRHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) ListStaffProfiles(c echo.Context) error {
	return h.legacy.ListStaffProfiles(c)
}

func (h *handler) CreateStaffProfile(c echo.Context) error {
	return h.legacy.CreateStaffProfile(c)
}

func (h *handler) GetStaffProfile(c echo.Context) error {
	return h.legacy.GetStaffProfile(c)
}

func (h *handler) GetMyStaffProfile(c echo.Context) error {
	return h.legacy.GetMyStaffProfile(c)
}

func (h *handler) UpdateStaffProfile(c echo.Context) error {
	return h.legacy.UpdateStaffProfile(c)
}

func (h *handler) ListLeaveRequests(c echo.Context) error {
	return h.legacy.ListLeaveRequests(c)
}

func (h *handler) CreateLeaveRequest(c echo.Context) error {
	return h.legacy.CreateLeaveRequest(c)
}

func (h *handler) GetLeaveRequest(c echo.Context) error {
	return h.legacy.GetLeaveRequest(c)
}

func (h *handler) ApproveLeaveRequest(c echo.Context) error {
	return h.legacy.ApproveLeaveRequest(c)
}

func (h *handler) RejectLeaveRequest(c echo.Context) error {
	return h.legacy.RejectLeaveRequest(c)
}

func (h *handler) CancelLeaveRequest(c echo.Context) error {
	return h.legacy.CancelLeaveRequest(c)
}

func (h *handler) GetAnalytics(c echo.Context) error {
	return h.legacy.GetAnalytics(c)
}

func (h *handler) SearchUsers(c echo.Context) error {
	return h.legacy.SearchUsers(c)
}

func (h *handler) SubmitApplication(c echo.Context) error {
	return h.legacy.SubmitApplication(c)
}

func (h *handler) ListApplications(c echo.Context) error {
	return h.legacy.ListApplications(c)
}

func (h *handler) GetApplication(c echo.Context) error {
	return h.legacy.GetApplication(c)
}

func (h *handler) ApproveApplication(c echo.Context) error {
	return h.legacy.ApproveApplication(c)
}

func (h *handler) RejectApplication(c echo.Context) error {
	return h.legacy.RejectApplication(c)
}
