package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

// SetupStudentRoutes registers student-related routes
func SetupStudentRoutes(public *echo.Group, protected *echo.Group, h *handlers.StudentHandler) {
	// Public routes
	public.POST("/students/apply", h.Apply)

	// Protected routes
	students := protected.Group("/students")
	{
		// Student Self-Service
		students.GET("/my-application", h.GetMyApplication)

		// Applications Management (Admin)

		students.GET("/applications", h.ListApplications, middleware.RequirePermission("view_students"))
		students.GET("/applications/:id", h.GetApplication, middleware.RequirePermission("view_students"))
		students.PUT("/applications/:id/status", h.UpdateApplicationStatus, middleware.RequirePermission("manage_students"))
		students.POST("/applications/:id/approve", h.ApproveApplication, middleware.RequirePermission("approve_applications"))

		// Student Management (Admin + Student Self)
		students.GET("", h.ListStudents, middleware.RequirePermission("view_students"))
		students.GET("/:id", h.GetStudent, middleware.RequirePermission("view_students")) // TODO: Allow student to view own
	}
}
