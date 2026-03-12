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
		payments.GET("", paymentHandler.ListPayments, middleware.RequirePermission("view_finance"))
		payments.GET("/:id", paymentHandler.GetPayment, middleware.RequirePermission("view_finance"))
		payments.PUT("/:id/verify", paymentHandler.VerifyPayment, middleware.RequirePermission("manage_finance"))
		payments.PUT("/:id/reject", paymentHandler.RejectPayment, middleware.RequirePermission("manage_finance"))
	}
}
