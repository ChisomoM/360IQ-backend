package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupSignatureRoutes(api *echo.Group, h *handlers.SignatureHandler) {
	sigs := api.Group("/signatures")
	sigs.POST("/request", h.RequestSignature, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/sign", h.Sign, middleware.RequirePermission("documents.sign"))
	sigs.POST("/:id/decline", h.Decline, middleware.RequirePermission("documents.sign"))
	sigs.GET("/my", h.MyRequests, middleware.RequirePermission("documents.sign"))
	sigs.GET("/document/:docId", h.DocumentRequests, middleware.RequirePermission("documents.read"))
}
