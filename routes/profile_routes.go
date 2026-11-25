package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/profiles"

	"github.com/labstack/echo/v4"
)

// setupProfileRoutes registers ProfileIQ (person and company profiles).
// profiles.view reads, profiles.manage writes, profiles.merge merges and undoes.
// Whether values are masked is decided inside the handlers by profiles.view_sensitive.
func (r *Router) setupProfileRoutes(api *echo.Group, h *profiles.Handler) {
	view := internalMiddleware.RequirePermission(profiles.PermView)
	manage := internalMiddleware.RequirePermission(profiles.PermManage)
	merge := internalMiddleware.RequirePermission(profiles.PermMerge)

	g := api.Group("/profiles")
	g.GET("/meta", h.Meta, view)

	g.GET("/people", h.ListPeople, view)
	g.POST("/people", h.CreatePerson, manage)
	g.POST("/people/check-duplicates", h.CheckPersonDuplicates, view)
	g.GET("/people/:id", h.GetPerson, view)
	g.PUT("/people/:id", h.UpdatePerson, manage)
	g.GET("/people/:id/timeline", h.PersonTimeline, view)
	g.POST("/people/:id/timeline", h.AddPersonInteraction, manage)
	g.POST("/people/:id/links", h.AddLink, manage)
	g.POST("/people/:id/job-change", h.ChangeJob, manage)
	g.PUT("/links/:id", h.UpdateLink, manage)
	g.POST("/fields/:id/confirm", h.ConfirmField, manage)

	g.GET("/companies", h.ListCompanies, view)
	g.POST("/companies", h.CreateCompany, manage)
	g.POST("/companies/check-duplicates", h.CheckCompanyDuplicates, view)
	g.GET("/companies/:id", h.GetCompany, view)
	g.PUT("/companies/:id", h.UpdateCompany, manage)
	g.GET("/companies/:id/people", h.CompanyPeople, view)
	g.GET("/companies/:id/timeline", h.CompanyTimeline, view)
	g.POST("/companies/:id/timeline", h.AddCompanyInteraction, manage)
	g.GET("/companies/:id/deals", h.CompanyDeals, view)
	g.GET("/companies/:id/contracts", h.CompanyContracts, view)
	g.GET("/companies/:id/documents", h.CompanyDocuments, view)
	g.POST("/companies/:id/documents", h.LinkCompanyDocument, manage)
	g.DELETE("/companies/:id/documents/:doc_id", h.UnlinkCompanyDocument, manage)

	g.GET("/duplicates", h.ListDuplicates, merge)
	g.POST("/duplicates/:id/resolve", h.ResolveDuplicate, merge)
	g.GET("/merges", h.ListMerges, merge)
	g.POST("/merges", h.Merge, merge)
	g.GET("/merges/:id", h.GetMerge, merge)
	g.POST("/merges/:id/undo", h.UndoMerge, merge)
}
