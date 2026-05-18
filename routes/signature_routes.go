package routes

import (
	"backend/middleware"
	"backend/modules/signatures"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupSignatureRoutes(api *echo.Group, h signatures.Handler) {
	sigs := api.Group("/signatures")
	sigs.POST("/request", h.RequestSignature, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/sign", h.Sign, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/decline", h.Decline, middleware.RequirePermission("documents.sign"))
	sigs.GET("/my", h.MyRequests, middleware.RequirePermission("documents.sign"))
	sigs.GET("/document/:docId", h.DocumentRequests, middleware.RequirePermission("documents.read"))

	// Saved signature assets — personal to the authenticated user, no extra permission required.
	me := api.Group("/me/signatures")
	me.GET("", h.ListMySignatures)
	me.POST("", h.SaveMySignature)
	me.PATCH("/:id/default", h.SetDefaultSignature)
	me.DELETE("/:id", h.DeleteMySignature)
}
