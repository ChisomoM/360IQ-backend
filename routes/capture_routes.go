package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/captures"
	"backend/modules/profiles"

	"github.com/labstack/echo/v4"
)

// setupCaptureRoutes registers CaptureIQ (getting leads into 360IQ).
//
//	capture.create  makes captures and reads your own
//	capture.review  lists, edits, rejects and confirms captures
//	profiles.manage is also needed to confirm, because confirming writes profiles
//
// Whether raw contact data, transcripts and images are visible is decided in the
// handlers by ownership and profiles.view_sensitive.
func (r *Router) setupCaptureRoutes(api *echo.Group, h *captures.Handler) {
	create := internalMiddleware.RequirePermission(captures.PermCreate)
	review := internalMiddleware.RequirePermission(captures.PermReview)
	either := internalMiddleware.RequireAnyPermission(captures.PermCreate, captures.PermReview)
	manage := internalMiddleware.RequirePermission(profiles.PermManage)
	viewProfiles := internalMiddleware.RequirePermission(profiles.PermView)

	g := api.Group("/captures")
	g.GET("/meta", h.Meta, either)
	g.GET("", h.List, either)
	g.GET("/count", h.Count, either)
	g.GET("/signals", h.Signals, viewProfiles)

	g.POST("/lead", h.CreateLead, create, manage)
	g.POST("/card", h.CreateCard, create)
	g.POST("/voice", h.CreateVoice, create)
	g.POST("/note", h.CreateNote, create)

	g.GET("/:id", h.Get, either)
	g.GET("/:id/image", h.Image, either)
	g.GET("/:id/audio", h.Audio, either)
	g.POST("/:id/transcript", h.Transcript, either)
	g.PUT("/:id", h.SaveDraft, review)
	g.POST("/:id/retry", h.Retry, either)
	g.POST("/:id/confirm", h.Confirm, review, manage)
	g.POST("/:id/reject", h.Reject, review)
}
