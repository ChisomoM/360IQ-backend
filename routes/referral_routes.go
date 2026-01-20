package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupReferralRoutes(api *echo.Group, referralHandler *handlers.ReferralHandler) {
	referrals := api.Group("/referrals")
	{
		referrals.GET("", referralHandler.ListReferrals, middleware.RequirePermission("manage_referrals"))
		referrals.PATCH("/:id/status", referralHandler.UpdateReferralStatus, middleware.RequirePermission("manage_referrals"))
		referrals.GET("/my", referralHandler.MyReferrals)
		referrals.GET("/my/stats", referralHandler.MyStats)
		referrals.POST("/:id/request-payout", referralHandler.RequestPayout)
	}
}
