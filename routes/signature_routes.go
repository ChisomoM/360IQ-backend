package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupSignatureRoutes(api *echo.Group, h *handlers.SignatureHandler) {
	sigs := api.Group("/signatures")
	sigs.POST("/request", h.RequestSignature, middleware.RequirePermission("request_signature"))
	sigs.POST("/:id/sign", h.Sign, middleware.RequirePermission("sign_documents"))
	sigs.POST("/:id/decline", h.Decline, middleware.RequirePermission("sign_documents"))
	sigs.GET("/my", h.MyRequests, middleware.RequirePermission("sign_documents"))
	sigs.GET("/document/:docId", h.DocumentRequests, middleware.RequirePermission("view_documents"))
}
