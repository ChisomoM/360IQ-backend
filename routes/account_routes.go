package routes

import (
	"backend/modules/accounts"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAccountRoutes(
	apiGroup *echo.Group,
	h accounts.Handler,
) {
	// Group accounts endpoints under /accounts
	accountsGroup := apiGroup.Group("/accounts")
	{
		accountsGroup.POST("", h.CreateAccount)
		accountsGroup.GET("", h.ListAccounts)
		accountsGroup.GET("/:id", h.GetAccount)
		accountsGroup.PUT("/:id", h.UpdateAccount)
		accountsGroup.DELETE("/:id", h.DeleteAccount)

		// Nested Contacts endpoints
		accountsGroup.POST("/:id/contacts", h.CreateContact)
		accountsGroup.GET("/:id/contacts", h.ListContacts)

		// Nested Business Units endpoints
		accountsGroup.POST("/:id/business-units", h.CreateBusinessUnit)
		accountsGroup.GET("/:id/business-units", h.ListBusinessUnits)
	}

	// direct endpoints for Contacts
	contactsGroup := apiGroup.Group("/contacts")
	{
		contactsGroup.PUT("/:id", h.UpdateContact)
		contactsGroup.DELETE("/:id", h.DeleteContact)
	}

	// direct endpoints for Business Units
	buGroup := apiGroup.Group("/business-units")
	{
		buGroup.PUT("/:id", h.UpdateBusinessUnit)
		buGroup.DELETE("/:id", h.DeleteBusinessUnit)
	}
}
