package routes

import (
	"backend/middleware"
	"backend/modules/documents"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDocumentRoutes(api *echo.Group, h documents.Handler) {
	documents := api.Group("/documents")
	{
		// New UNIDIMS DMS Endpoints
		documents.POST("", h.CreateDocument, middleware.RequirePermission("documents.create"))
		documents.GET("", h.ListDocuments, middleware.RequirePermission("documents.read"))
		documents.GET("/:id", h.GetDocument, middleware.RequirePermission("documents.read"))
		documents.PATCH("/:id", h.UpdateDocument, middleware.RequirePermission("documents.update"))
		documents.DELETE("/:id", h.DeleteDocument, middleware.RequirePermission("documents.delete"))
		documents.GET("/:id/versions", h.GetVersions, middleware.RequirePermission("documents.read"))
		documents.POST("/:id/versions", h.CreateVersion, middleware.RequireAnyPermission("documents.update", "documents.sign", "documents.read"))
		documents.GET("/:id/download", h.DownloadDocument, middleware.RequireAnyPermission("documents.read", "documents.sign"))
		documents.GET("/:id/access-logs", h.GetDocumentAccessLogs, middleware.RequirePermission("documents.read"))
	}
}
