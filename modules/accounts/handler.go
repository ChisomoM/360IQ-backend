package accounts

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"backend/models"
	"backend/modules/profiles"
	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct {
	service          Service
	onCompanyCreated CompanyCreatedHook
}

var _ Handler = (*handler)(nil)

// SetOnCompanyCreated implements Handler.
func (h *handler) SetOnCompanyCreated(hook CompanyCreatedHook) { h.onCompanyCreated = hook }

// companyCreated calls the hook for a company that CreateAccount really
// created, without letting it fail the request.
func (h *handler) companyCreated(c echo.Context, db *gorm.DB, tenantID string, dto *AccountDTO) {
	if h.onCompanyCreated == nil || dto == nil || dto.LinkedExisting {
		return
	}
	id, err := uuid.Parse(dto.ID)
	if err != nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			c.Logger().Errorf("accounts: company created hook panicked")
		}
	}()
	actor := actorOf(c)
	actor.TenantID = tenantID
	h.onCompanyCreated(c.Request().Context(), db.Session(&gorm.Session{NewDB: true}), actor, id)
}

// Masking. Viewers without profiles.view_sensitive get phone, email, notes and
// similar values masked in every response, and can never write a masked value back.

func maskAccountDTO(d *AccountDTO) {
	if d == nil {
		return
	}
	d.Phone = profiles.MaskValue("phone", d.Phone)
	d.Email = profiles.MaskValue("email", d.Email)
	d.Notes = profiles.MaskValue("notes", d.Notes)
	d.TaxNumber = profiles.MaskValue("tax_number", d.TaxNumber)
	for i := range d.Contacts {
		maskContactDTO(&d.Contacts[i])
	}
}

func maskContactDTO(d *ContactDTO) {
	if d == nil {
		return
	}
	d.Email = profiles.MaskValue("email", d.Email)
	d.Phone = profiles.MaskValue("phone", d.Phone)
	d.Mobile = profiles.MaskValue("mobile", d.Mobile)
	d.LinkedInURL = profiles.MaskValue("linkedin_url", d.LinkedInURL)
	d.Notes = profiles.MaskValue("notes", d.Notes)
}

// keepIfMasked returns the stored value when the incoming one is a masked
// placeholder, or (for a viewer who cannot see the field) empty.
func keepIfMasked(incoming, stored string, masked bool) string {
	if profiles.ContainsMask(incoming) || (masked && incoming == "") {
		return stored
	}
	return incoming
}

func hasMask(vals ...string) bool {
	for _, v := range vals {
		if profiles.ContainsMask(v) {
			return true
		}
	}
	return false
}

// actorOf is the signed-in user as ProfileIQ sees them.
func actorOf(c echo.Context) profiles.Actor {
	tenantID, _ := c.Get("tenantID").(string)
	uid, _ := uuid.Parse(fmt.Sprint(c.Get("user_id")))
	user, _ := c.Get("user").(*models.User)
	return profiles.Actor{UserID: uid, TenantID: tenantID, CanSeeSensitive: profiles.ViewerCanSeeSensitive(c), User: user}
}

// writeFailure answers a failed write: a possible duplicate is a 409 with the matches (the
// screens offer "create anyway"), a conflict is a 409, anything else a 400.
func writeFailure(c echo.Context, err error) error {
	var dup *DuplicateError
	if errors.As(err, &dup) {
		return c.JSON(http.StatusConflict, response.Success(map[string]interface{}{
			"outcome": profiles.OutcomePossible, "decision_required": dup.Entity, "match": dup.Match.MaskedForViewer(actorOf(c)),
		}))
	}
	if errors.Is(err, profiles.ErrConflict) {
		return c.JSON(http.StatusConflict, response.Error(profiles.UserMessage(err)))
	}
	return c.JSON(http.StatusBadRequest, response.Error(profiles.UserMessage(err)))
}

func (h *handler) CreateAccount(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)

	var req CreateAccountRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if hasMask(req.Phone, req.Email, req.Notes, req.TaxNumber) {
		return c.JSON(http.StatusBadRequest, response.Error("Masked values cannot be saved"))
	}

	dto, err := h.service.CreateAccount(dbConn, actorOf(c), tenantID, req)
	if err != nil {
		return writeFailure(c, err)
	}
	h.companyCreated(c, dbConn, tenantID, dto)
	if !profiles.ViewerCanSeeSensitive(c) {
		maskAccountDTO(dto)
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
	if !profiles.ViewerCanSeeSensitive(c) {
		maskAccountDTO(dto)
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

	sensitive := profiles.ViewerCanSeeSensitive(c)
	dtos, total, err := h.service.ListAccounts(dbConn, search, lifecycleStage, industry, ownerID, page, pageSize, sensitive)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list accounts"))
	}
	if !sensitive {
		for _, d := range dtos {
			maskAccountDTO(d)
		}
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

	sensitive := profiles.ViewerCanSeeSensitive(c)
	var stored models.Account
	if err := dbConn.First(&stored, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Account not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update account"))
	}
	// masked values (or blanks a masked viewer cannot have meant) never overwrite stored ones
	req.Phone = keepIfMasked(req.Phone, stored.Phone, !sensitive)
	req.Email = keepIfMasked(req.Email, stored.Email, !sensitive)
	req.Notes = keepIfMasked(req.Notes, stored.Notes, !sensitive)
	req.TaxNumber = keepIfMasked(req.TaxNumber, stored.TaxNumber, !sensitive)

	dto, err := h.service.UpdateAccount(dbConn, actorOf(c), id, req)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Account not found"))
		}
		return writeFailure(c, err)
	}
	if !sensitive {
		maskAccountDTO(dto)
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Account updated successfully", dto))
}

func (h *handler) DeleteAccount(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.DeleteAccount(dbConn, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete account"))
	}

	return c.NoContent(http.StatusNoContent)
}

func (h *handler) CreateContact(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	dbConn := c.Get("db").(*gorm.DB)
	accountID := c.Param("id")

	var req CreateContactRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if hasMask(req.Email, req.Phone, req.Mobile, req.LinkedInURL, req.Notes) {
		return c.JSON(http.StatusBadRequest, response.Error("Masked values cannot be saved"))
	}

	dto, err := h.service.CreateContact(dbConn, actorOf(c), tenantID, accountID, req)
	if err != nil {
		return writeFailure(c, err)
	}
	if !profiles.ViewerCanSeeSensitive(c) {
		maskContactDTO(dto)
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
	if !profiles.ViewerCanSeeSensitive(c) {
		for _, d := range dtos {
			maskContactDTO(d)
		}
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

	sensitive := profiles.ViewerCanSeeSensitive(c)
	var stored models.Contact
	if err := dbConn.First(&stored, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Contact not found"))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update contact"))
	}
	req.Email = keepIfMasked(req.Email, stored.Email, !sensitive)
	req.Phone = keepIfMasked(req.Phone, stored.Phone, !sensitive)
	req.Mobile = keepIfMasked(req.Mobile, stored.Mobile, !sensitive)
	req.LinkedInURL = keepIfMasked(req.LinkedInURL, stored.LinkedInURL, !sensitive)
	req.Notes = keepIfMasked(req.Notes, stored.Notes, !sensitive)

	dto, err := h.service.UpdateContact(dbConn, actorOf(c), id, req)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return c.JSON(http.StatusNotFound, response.Error("Contact not found"))
		}
		return writeFailure(c, err)
	}
	if !sensitive {
		maskContactDTO(dto)
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Contact updated successfully", dto))
}

func (h *handler) DeleteContact(c echo.Context) error {
	dbConn := c.Get("db").(*gorm.DB)
	id := c.Param("id")

	if err := h.service.DeleteContact(dbConn, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete contact"))
	}

	return c.NoContent(http.StatusNoContent)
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

	return c.NoContent(http.StatusNoContent)
}
