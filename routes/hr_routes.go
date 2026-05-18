package routes

import (
	"backend/middleware"
	"backend/modules/hr"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupHRRoutes(unprotectedAPI *echo.Group, api *echo.Group, h hr.Handler) {
	// Public route — no JWT required (staff self-onboarding portal)
	unprotectedAPI.POST("/hr/applications", h.SubmitApplication)

	hr := api.Group("/hr")

	// Staff Profiles
	hr.GET("/staff", h.ListStaffProfiles, middleware.RequirePermission("hr.staff.view"))
	hr.POST("/staff", h.CreateStaffProfile, middleware.RequirePermission("hr.staff.manage"))
	hr.GET("/staff/:id", h.GetStaffProfile, middleware.RequirePermission("hr.staff.view"))
	hr.PATCH("/staff/:id", h.UpdateStaffProfile, middleware.RequirePermission("hr.staff.manage"))

	// Own profile — any authenticated staff member can view their own
	hr.GET("/me", h.GetMyStaffProfile)

	// Leave Requests
	// Staff submit their own; HR Officers/Dept Heads view and manage all
	hr.POST("/leave", h.CreateLeaveRequest, middleware.RequirePermission("hr.leave.request"))
	hr.GET("/leave", h.ListLeaveRequests, middleware.RequirePermission("hr.leave.view"))
	hr.GET("/leave/:id", h.GetLeaveRequest, middleware.RequirePermission("hr.leave.view"))
	hr.POST("/leave/:id/approve", h.ApproveLeaveRequest, middleware.RequirePermission("hr.leave.manage"))
	hr.POST("/leave/:id/reject", h.RejectLeaveRequest, middleware.RequirePermission("hr.leave.manage"))
	hr.POST("/leave/:id/cancel", h.CancelLeaveRequest, middleware.RequirePermission("hr.leave.request"))

	// Staff Applications (HR Officer management)
	hr.GET("/applications", h.ListApplications, middleware.RequirePermission("hr.applications.view"))
	hr.GET("/applications/:id", h.GetApplication, middleware.RequirePermission("hr.applications.view"))
	hr.POST("/applications/:id/approve", h.ApproveApplication, middleware.RequirePermission("hr.applications.manage"))
	hr.POST("/applications/:id/reject", h.RejectApplication, middleware.RequirePermission("hr.applications.manage"))

	// Analytics
	hr.GET("/analytics", h.GetAnalytics, middleware.RequirePermission("hr.analytics.view"))

	// User search — for linking a user account to a staff profile
	hr.GET("/users/search", h.SearchUsers, middleware.RequirePermission("hr.staff.manage"))
}
