package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func SetupPaymentRoutes(g *echo.Group, paymentHandler *handlers.PaymentHandler) {
	payments := g.Group("/payments")
	{
		payments.POST("", paymentHandler.CreatePayment, middleware.RequirePermission("manage_finance"))
		payments.GET("", paymentHandler.ListPayments, middleware.RequirePermission("manage_finance"))
	}
}
