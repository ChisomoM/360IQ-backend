package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDocumentRoutes(api *echo.Group, h *handlers.DocumentHandler) {
	documents := api.Group("/documents")
	{
		// New UNIDIS DMS Endpoints
		documents.POST("", h.CreateDocument, middleware.RequirePermission("upload_documents"))
		documents.GET("", h.ListDocuments, middleware.RequirePermission("view_documents"))
		documents.GET("/:id", h.GetDocument, middleware.RequirePermission("view_documents"))
		documents.POST("/:id/versions", h.CreateVersion, middleware.RequirePermission("manage_documents"))

		// Note: Legacy endpoints (ReviewDocument, GetUserReviews)
		// are still wired via setupUserRoutes for backward compatibility.
		// If needed, they can be duplicated or moved here.
	}
}
