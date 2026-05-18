package routes

import (
	"backend/modules/auth"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAuthRoutes(authGroup *echo.Group, authHandler auth.Handler) {
	authGroup.POST("/login", authHandler.Login)
	authGroup.POST("/register", authHandler.Register)
	authGroup.POST("/refresh-token", authHandler.RefreshToken)
	authGroup.POST("/forgot-password", authHandler.RequestPasswordReset)
	authGroup.POST("/reset-password", authHandler.ResetPassword)
	authGroup.POST("/verify", authHandler.Verify)
}
