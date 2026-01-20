package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupBlogRoutes(api *echo.Group, public *echo.Group, h *handlers.BlogHandler) {
	// Public routes
	public.GET("/blogs", h.ListBlogs)
	public.GET("/blogs/:id", h.GetBlog)

	// Admin routes
	admin := api.Group("/blogs")
	{
		admin.GET("", h.ListBlogs, middleware.RequirePermission("manage_blogs"))
		admin.POST("", h.CreateBlog, middleware.RequirePermission("manage_blogs"))
		admin.PUT("/:id", h.UpdateBlog, middleware.RequirePermission("manage_blogs"))
		admin.DELETE("/:id", h.DeleteBlog, middleware.RequirePermission("manage_blogs"))
	}
}
