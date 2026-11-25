package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/accounts"
	"backend/modules/profiles"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAccountRoutes(
	apiGroup *echo.Group,
	h accounts.Handler,
) {
	// Reading needs profiles.view and changing needs profiles.manage. Responses
	// are masked for users without profiles.view_sensitive (see accounts/handler.go).
	view := internalMiddleware.RequirePermission(profiles.PermView)
	manage := internalMiddleware.RequirePermission(profiles.PermManage)

	// Group accounts endpoints under /accounts
	accountsGroup := apiGroup.Group("/accounts")
	{
		accountsGroup.POST("", h.CreateAccount, manage)
		accountsGroup.GET("", h.ListAccounts, view)
		accountsGroup.GET("/:id", h.GetAccount, view)
		accountsGroup.PUT("/:id", h.UpdateAccount, manage)
		accountsGroup.DELETE("/:id", h.DeleteAccount, manage)

		// Nested Contacts endpoints
		accountsGroup.POST("/:id/contacts", h.CreateContact, manage)
		accountsGroup.GET("/:id/contacts", h.ListContacts, view)

		// Nested Business Units endpoints
		accountsGroup.POST("/:id/business-units", h.CreateBusinessUnit, manage)
		accountsGroup.GET("/:id/business-units", h.ListBusinessUnits, view)
	}

	// direct endpoints for Contacts
	contactsGroup := apiGroup.Group("/contacts")
	{
		contactsGroup.PUT("/:id", h.UpdateContact, manage)
		contactsGroup.DELETE("/:id", h.DeleteContact, manage)
	}

	// direct endpoints for Business Units
	buGroup := apiGroup.Group("/business-units")
	{
		buGroup.PUT("/:id", h.UpdateBusinessUnit, manage)
		buGroup.DELETE("/:id", h.DeleteBusinessUnit, manage)
	}
}
