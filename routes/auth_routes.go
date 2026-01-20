package routes

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAuthRoutes(auth *echo.Group, authHandler *handlers.AuthHandler) {
	auth.POST("/login", authHandler.Login)
}
