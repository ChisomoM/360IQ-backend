package routes

import (
	"backend/middleware"
	"backend/modules/onboarding"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupOnboardingRoutes(
	apiGroup *echo.Group,
	onboardingHandler onboarding.Handler,
) {
	// 1. Public endpoints (no authentication required)
	public := r.Echo.Group("/api/v1/onboarding/invitations")
	{
		public.GET("/preview", onboardingHandler.PreviewInvitation)
		public.POST("/claim", onboardingHandler.ClaimInvitation)
		public.GET("/latest-debug", onboardingHandler.LatestDebug)
	}

	// 2. Self-service onboarding endpoints (requires JWT + Tenant resolved, but bypasses OnboardingGate)
	client := apiGroup.Group("/onboarding")
	{
		client.GET("/status", onboardingHandler.GetStatus)
		client.PUT("/details", onboardingHandler.UpdateDraft)
		client.POST("/submit", onboardingHandler.Submit)
		client.POST("/documents", onboardingHandler.UploadDocument)
		client.GET("/timeline", onboardingHandler.GetTimeline)
		client.GET("/documents/download", onboardingHandler.DownloadDocument)
	}

	// 3. ControlHub admin onboarding endpoints (requires JWT + ControlHubOnly)
	admin := r.Echo.Group("/api/v1/controlhub/admin/onboarding")
	admin.Use(middleware.JWTMiddleware(r.Config))
	admin.Use(middleware.ControlHubOnly())
	{
		admin.GET("", onboardingHandler.AdminList)
		admin.POST("/initiate", onboardingHandler.InitiateOnboarding)
		admin.GET("/export", onboardingHandler.AdminExport)
		admin.GET("/documents/download", onboardingHandler.AdminDownloadDocument)
		admin.GET("/:id", onboardingHandler.AdminGet)
		admin.GET("/:id/timeline", onboardingHandler.AdminGetTimeline)
		admin.POST("/:id/transition", onboardingHandler.AdminTransition)
		admin.POST("/documents/:id/verify", onboardingHandler.AdminVerifyDocument)
		admin.POST("/:id/resend-invitation", onboardingHandler.AdminResendInvitation)
	}
}
