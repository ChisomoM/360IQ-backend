package accounts

import (
	"net/http"
	"strconv"

	"backend/pkg/response"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct {
	service Service
}

var _ Handler = (*handler)(nil)

func (h *handler) CreateAccount(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)

	var req CreateAccountRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.CreateAccount(dbConn, tenantID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Account created successfully", dto))
}

func (h *handler) GetAccount(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	dto, err := h.service.GetAccount(dbConn, id)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Account not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to get account"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

func (h *handler) ListAccounts(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	search := c.QueryParam("search")
	lifecycleStage := c.QueryParam("lifecycle_stage")
	industry := c.QueryParam("industry")
	ownerID := c.QueryParam("owner_id")

	page, _ := strconv.Atoi(c.QueryParam("page"))
	pageSize, _ := strconv.Atoi(c.QueryParam("page_size"))

	dtos, total, err := h.service.ListAccounts(dbConn, search, lifecycleStage, industry, ownerID, page, pageSize)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list accounts"))
	}

	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"items":     dtos,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	}))
}

func (h *handler) UpdateAccount(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	var req CreateAccountRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateAccount(dbConn, id, req)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Account not found"))
		}
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Account updated successfully", dto))
}

func (h *handler) DeleteAccount(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.DeleteAccount(dbConn, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete account"))
	}

	return c.JSON(http.StatusNoContent, response.Success(nil))
}

func (h *handler) CreateContact(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	accountID := c.Param("id")

	var req CreateContactRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.CreateContact(dbConn, tenantID, accountID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Contact added successfully", dto))
}

func (h *handler) ListContacts(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	accountID := c.Param("id")

	dtos, err := h.service.ListContacts(dbConn, accountID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list contacts"))
	}

	return c.JSON(http.StatusOK, response.Success(dtos))
}

func (h *handler) UpdateContact(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	var req CreateContactRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateContact(dbConn, id, req)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Contact not found"))
		}
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Contact updated successfully", dto))
}

func (h *handler) DeleteContact(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.DeleteContact(dbConn, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete contact"))
	}

	return c.JSON(http.StatusNoContent, response.Success(nil))
}

func (h *handler) CreateBusinessUnit(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	accountID := c.Param("id")

	var req CreateBusinessUnitRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.CreateBusinessUnit(dbConn, tenantID, accountID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Business unit created successfully", dto))
}

func (h *handler) ListBusinessUnits(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	accountID := c.Param("id")

	dtos, err := h.service.ListBusinessUnits(dbConn, accountID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list business units"))
	}

	return c.JSON(http.StatusOK, response.Success(dtos))
}

func (h *handler) UpdateBusinessUnit(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	var req CreateBusinessUnitRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateBusinessUnit(dbConn, id, req)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Business unit not found"))
		}
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Business unit updated successfully", dto))
}

func (h *handler) DeleteBusinessUnit(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.DeleteBusinessUnit(dbConn, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete business unit"))
	}

	return c.JSON(http.StatusNoContent, response.Success(nil))
}
