package departments

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct{}

var _ Handler = (*handler)(nil)

// scope is the request's db and tenant, as set by the tenant middleware. The
// tenant always comes from here, never from a request body.
func scope(c echo.Context) (*gorm.DB, string, bool) {
	db, ok := c.Get("db").(*gorm.DB)
	tenantID, _ := c.Get("tenantID").(string)
	if !ok || db == nil || tenantID == "" {
		return nil, "", false
	}
	return db, tenantID, true
}

func noDB(c echo.Context) error {
	return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
}

func badBody(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
}

// fail maps service errors to HTTP answers, keeping the messages the frontend shows.
func fail(c echo.Context, err error, notFoundMsg, internalMsg string) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error(notFoundMsg))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error(UserMessage(err)))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	}
	c.Logger().Errorf("departments: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error(internalMsg))
}

// decode reads a JSON body into v. An empty body leaves v as it is.
func decode(c echo.Context, v interface{}) error {
	err := json.NewDecoder(io.LimitReader(c.Request().Body, 1<<20)).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func uuidParam(c echo.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param(name)))
	return id, err == nil
}

func badDept(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
}

func badUser(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
}

func pageOf(c echo.Context) Page {
	p := Page{Page: 1, Limit: 20}
	if n, err := strconv.Atoi(c.QueryParam("page")); err == nil && n > 0 {
		p.Page = n
	}
	if n, err := strconv.Atoi(c.QueryParam("limit")); err == nil && n > 0 {
		p.Limit = n
	}
	return p.norm()
}

const notMember = "User is not assigned to this department"

// ---- departments ----

type departmentRequest struct {
	Name         string     `json:"name"`
	Code         string     `json:"code"`
	Description  string     `json:"description"`
	ParentDeptID *uuid.UUID `json:"parent_dept_id"`
	IsActive     *bool      `json:"is_active"`
}

func (h *handler) CreateDepartment(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	var req departmentRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	d, err := CreateDepartment(db, tenantID, DepartmentInput(req))
	if err != nil {
		return fail(c, err, "", "Failed to create department")
	}
	return c.JSON(http.StatusCreated, response.Success(d))
}

func (h *handler) ListDepartments(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	depts, err := ListDepartments(db, tenantID)
	if err != nil {
		return fail(c, err, "", "Failed to list departments")
	}
	return c.JSON(http.StatusOK, response.Success(depts))
}

func (h *handler) GetDepartment(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	d, err := GetDepartment(db, tenantID, id)
	if err != nil {
		return fail(c, err, "Department not found", "Failed to fetch department")
	}
	return c.JSON(http.StatusOK, response.Success(d))
}

func isNull(r json.RawMessage) bool { return strings.TrimSpace(string(r)) == "null" }

// parsePatch reads the editable fields of a PUT body; other keys are ignored.
func parsePatch(raw map[string]json.RawMessage) (DepartmentPatch, error) {
	var p DepartmentPatch
	for k, v := range raw {
		switch k {
		case "name", "code", "description":
			s := ""
			if !isNull(v) {
				if err := json.Unmarshal(v, &s); err != nil {
					return p, invalid("%s must be text", k)
				}
			}
			switch k {
			case "name":
				p.Name = &s
			case "code":
				p.Code = &s
			default:
				p.Description = &s
			}
		case "is_active":
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				return p, invalid("is_active must be true or false")
			}
			p.IsActive = &b
		case "parent_dept_id":
			p.ParentDeptID.Set = true
			if isNull(v) {
				continue
			}
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return p, invalid("invalid parent_dept_id")
			}
			if s = strings.TrimSpace(s); s != "" {
				id, err := uuid.Parse(s)
				if err != nil {
					return p, invalid("invalid parent_dept_id")
				}
				p.ParentDeptID.Value = &id
			}
		}
	}
	return p, nil
}

func (h *handler) UpdateDepartment(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	raw := map[string]json.RawMessage{}
	if err := decode(c, &raw); err != nil {
		return badBody(c)
	}
	p, err := parsePatch(raw)
	if err != nil {
		return fail(c, err, "", "Failed to update department")
	}
	if err := UpdateDepartment(db, tenantID, id, p); err != nil {
		return fail(c, err, "Department not found", "Failed to update department")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Department updated successfully", nil))
}

func (h *handler) DeleteDepartment(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	if err := DeleteDepartment(db, tenantID, id); err != nil {
		return fail(c, err, "Department not found", "Failed to delete department")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Department deleted successfully", nil))
}

// ---- members, statistics and documents ----

func (h *handler) GetDepartmentUsers(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	pg := pageOf(c)
	users, total, err := GetDepartmentUsers(db, tenantID, id, pg)
	if err != nil {
		return fail(c, err, "Department not found", "Failed to fetch department users")
	}
	return c.JSON(http.StatusOK, response.PrepareListResponse(users, int(total), pg.Page, pg.Limit))
}

func (h *handler) GetDepartmentStatistics(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	s, err := GetStatistics(db, tenantID, id)
	if err != nil {
		return fail(c, err, "Department not found", "Failed to fetch department statistics")
	}
	return c.JSON(http.StatusOK, response.Success(s))
}

func (h *handler) GetDepartmentDocuments(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	pg := pageOf(c)
	docs, total, err := GetDepartmentDocuments(db, tenantID, id, pg)
	if err != nil {
		return fail(c, err, "Department not found", "Failed to fetch department documents")
	}
	return c.JSON(http.StatusOK, response.PrepareListResponse(docs, int(total), pg.Page, pg.Limit))
}

func (h *handler) AssignUsers(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	var req struct {
		UserIDs []uuid.UUID `json:"user_ids"`
	}
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	if len(req.UserIDs) == 0 {
		return c.JSON(http.StatusBadRequest, response.Error("At least one user ID is required"))
	}
	if err := AssignUsers(db, tenantID, id, req.UserIDs); err != nil {
		return fail(c, err, "Department not found", "Failed to assign users to department")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Users assigned to department", nil))
}

func (h *handler) RemoveUser(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	userID, ok := uuidParam(c, "userId")
	if !ok {
		return badUser(c)
	}
	if err := RemoveUser(db, tenantID, id, userID); err != nil {
		return fail(c, err, notMember, "Failed to remove user from department")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("User removed from department", nil))
}

func (h *handler) ToggleHead(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	userID, ok := uuidParam(c, "userId")
	if !ok {
		return badUser(c)
	}
	var req struct {
		IsDeptHead bool `json:"is_dept_head"`
	}
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	if err := SetHead(db, tenantID, id, userID, req.IsDeptHead); err != nil {
		return fail(c, err, notMember, "Failed to update head status")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Head status updated", nil))
}

func (h *handler) UpdateUserPermissions(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := uuidParam(c, "id")
	if !ok {
		return badDept(c)
	}
	userID, ok := uuidParam(c, "userId")
	if !ok {
		return badUser(c)
	}
	var req struct {
		PermissionCodes []string `json:"permission_codes"`
	}
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	if err := SetPermissions(db, tenantID, id, userID, req.PermissionCodes); err != nil {
		return fail(c, err, notMember, "Failed to update permissions")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permissions updated", nil))
}

func (h *handler) SearchUsers(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	q := c.QueryParam("q")
	if strings.TrimSpace(q) == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Search query is required"))
	}
	limit := 50
	if n, err := strconv.Atoi(c.QueryParam("limit")); err == nil && n > 0 {
		limit = n
	}
	var deptID *uuid.UUID
	if s := strings.TrimSpace(c.QueryParam("department_id")); s != "" && s != "null" {
		id, err := uuid.Parse(s)
		if err != nil {
			return badDept(c)
		}
		deptID = &id
	}
	out, err := SearchUsers(db, tenantID, deptID, q, limit)
	if err != nil {
		return fail(c, err, "", "Failed to search users")
	}
	return c.JSON(http.StatusOK, response.Success(out))
}
