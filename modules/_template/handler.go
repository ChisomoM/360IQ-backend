package MODULENAME

import (
	"errors"
	"net/http"

	"backend/pkg/response"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// handler is the unexported implementation of Handler.
// It receives the Service in the constructor and uses it to process requests.
type handler struct {
	service Service
}

// Create handles POST requests to create a new entity
func (h *handler) Create(c echo.Context) error {
	// Tenant-scoped DB from the tenant middleware: reads are filtered to the
	// tenant and creates are stamped with it (see db.ScopeToTenant).
	db := c.Get("db").(*gorm.DB)

	var req CreateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.Create(db, req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create entity"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Entity created", dto))
}

// Get handles GET requests to retrieve an entity by ID
func (h *handler) Get(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	dto, err := h.service.Get(db, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.JSON(http.StatusNotFound, response.Error("Entity not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to get entity"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

// List handles GET requests to retrieve all entities
func (h *handler) List(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	dtos, err := h.service.List(db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list entities"))
	}

	return c.JSON(http.StatusOK, response.Success(dtos))
}

// Update handles PUT requests to update an entity
func (h *handler) Update(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	var req CreateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.Update(db, id, req)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.JSON(http.StatusNotFound, response.Error("Entity not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update entity"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Entity updated", dto))
}

// Delete handles DELETE requests to delete an entity
func (h *handler) Delete(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.Delete(db, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete entity"))
	}

	return c.NoContent(http.StatusNoContent)
}
