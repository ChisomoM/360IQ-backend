package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupSignatureRoutes(api *echo.Group, h *handlers.SignatureHandler, ush *handlers.UserSignatureHandler) {
	sigs := api.Group("/signatures")
	sigs.POST("/request", h.RequestSignature, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/sign", h.Sign, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/decline", h.Decline, middleware.RequirePermission("documents.sign"))
	sigs.GET("/my", h.MyRequests, middleware.RequirePermission("documents.sign"))
	sigs.GET("/document/:docId", h.DocumentRequests, middleware.RequirePermission("documents.read"))

	// Saved signature assets — personal to the authenticated user, no extra permission required.
	me := api.Group("/me/signatures")
	me.GET("", ush.ListMySignatures)
	me.POST("", ush.SaveMySignature)
	me.PATCH("/:id/default", ush.SetDefaultSignature)
	me.DELETE("/:id", ush.DeleteMySignature)
}
