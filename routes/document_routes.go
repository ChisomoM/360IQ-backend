package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDocumentRoutes(api *echo.Group, h *handlers.DocumentHandler) {
	documents := api.Group("/documents")
	{
		// New UNIDIMS DMS Endpoints
		documents.POST("", h.CreateDocument, middleware.RequirePermission("upload_documents"))
		documents.GET("", h.ListDocuments, middleware.RequirePermission("view_documents"))
		documents.GET("/:id", h.GetDocument, middleware.RequirePermission("view_documents"))
		documents.PATCH("/:id", h.UpdateDocument, middleware.RequirePermission("manage_documents"))
		documents.DELETE("/:id", h.DeleteDocument, middleware.RequirePermission("manage_documents"))
		documents.GET("/:id/versions", h.GetVersions, middleware.RequirePermission("view_documents"))
		documents.POST("/:id/versions", h.CreateVersion, middleware.RequireAnyPermission("manage_documents", "sign_documents", "view_documents"))
		documents.GET("/:id/download", h.DownloadDocument, middleware.RequireAnyPermission("view_documents", "sign_documents"))

		// Note: Legacy endpoints (ReviewDocument, GetUserReviews)
		// are still wired via setupUserRoutes for backward compatibility.
		// If needed, they can be duplicated or moved here.
	}
}
