package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupUserRoutes(api *echo.Group, userHandler *handlers.UserHandler, authHandler *handlers.AuthHandler, documentHandler *handlers.DocumentHandler) {
	api.GET("/auth/me", authHandler.Me)

	users := api.Group("/users")
	{
		users.GET("", userHandler.ListUsers, middleware.RequirePermission("view_region_members"))
		users.POST("", userHandler.CreateUser, middleware.RequirePermission("manage_users"))
		users.POST("/:id/approve", userHandler.ApproveUser, middleware.RequirePermission("approve_members_single"))
		users.POST("/:id/reject", userHandler.RejectUser, middleware.RequirePermission("delete_member"))
		users.POST("/:id/toggle-active", userHandler.ToggleUserActive, middleware.RequirePermission("manage_users"))
		users.PUT("/:id", userHandler.UpdateUserProfile, middleware.RequirePermission("edit_member"))
		users.POST("/bulk-active", userHandler.BulkToggleActive, middleware.RequirePermission("approve_members_batch"))
		users.POST("/:id/regions", userHandler.AssignRegions, middleware.RequirePermission("manage_users"))
		users.GET("/:id/download-form", userHandler.DownloadMembershipForm, middleware.RequirePermission("view_region_members"))

		// Document Reviews
		users.POST("/:id/documents/review", documentHandler.ReviewDocument)
		users.GET("/:id/documents/reviews", documentHandler.GetUserReviews)
	}
}
