package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type HRHandler struct {
	hrService *services.HRService
}

func NewHRHandler(hrService *services.HRService) *HRHandler {
	return &HRHandler{hrService: hrService}
}

// ─── Staff Profiles ──────────────────────────────────────────────────────────

// ListStaffProfiles handles GET /api/v1/hr/staff
// tenantOf is the signed-in tenant. The tenant-scoped db filters reads by it
// but does not fill it in on create, so every create sets it from here.
func tenantOf(c echo.Context) string {
	t, _ := c.Get("tenantID").(string)
	return t
}

func (h *HRHandler) ListStaffProfiles(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	filters := map[string]interface{}{}
	if deptID := c.QueryParam("department_id"); deptID != "" {
		filters["department_id"] = deptID
	}
	if empType := c.QueryParam("employment_type"); empType != "" {
		filters["employment_type"] = empType
	}

	profiles, err := h.hrService.ListStaffProfiles(tenantDB, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list staff profiles"))
	}
	return c.JSON(http.StatusOK, response.Success(profiles))
}

// CreateStaffProfile handles POST /api/v1/hr/staff
func (h *HRHandler) CreateStaffProfile(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var profile models.StaffProfile
	if err := c.Bind(&profile); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	profile.TenantID = tenantOf(c)
	if err := h.hrService.CreateStaffProfile(tenantDB, &profile); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusCreated, response.Success(profile))
}

// GetStaffProfile handles GET /api/v1/hr/staff/:id
func (h *HRHandler) GetStaffProfile(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid staff profile ID"))
	}

	profile, err := h.hrService.GetStaffProfile(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Staff profile not found"))
	}
	return c.JSON(http.StatusOK, response.Success(profile))
}

// GetMyStaffProfile handles GET /api/v1/hr/me — staff fetching their own profile
func (h *HRHandler) GetMyStaffProfile(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user session"))
	}

	profile, err := h.hrService.GetStaffProfileByUserID(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Staff profile not found"))
	}
	return c.JSON(http.StatusOK, response.Success(profile))
}

// UpdateStaffProfile handles PATCH /api/v1/hr/staff/:id
func (h *HRHandler) UpdateStaffProfile(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid staff profile ID"))
	}

	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.hrService.UpdateStaffProfile(tenantDB, id, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update staff profile"))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Staff profile updated", nil))
}

// ─── Leave Requests ──────────────────────────────────────────────────────────

// ListLeaveRequests handles GET /api/v1/hr/leave
// HR Officers see all; staff see their own (scoped by middleware/permission)
func (h *HRHandler) ListLeaveRequests(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	filters := map[string]interface{}{}
	if status := c.QueryParam("status"); status != "" {
		filters["status"] = status
	}
	if leaveType := c.QueryParam("leave_type"); leaveType != "" {
		filters["leave_type"] = leaveType
	}
	// Staff not holding hr.leave.manage can only see their own requests
	actor, _ := c.Get("user").(*models.User)
	if actor != nil {
		tenantDB, ok := c.Get("db").(*gorm.DB)
		tenantID, _ := c.Get("tenantID").(string)
		if ok && tenantDB != nil {
			rbacSvc := services.NewRBACService()
			hasPerm, _ := rbacSvc.HasPermission(tenantDB, tenantID, actor.ID, "hr.leave.manage")
			if !hasPerm {
				filters["staff_id"] = actor.ID.String()
			}
		} else {
			filters["staff_id"] = actor.ID.String()
		}
	}

	reqs, err := h.hrService.ListLeaveRequests(tenantDB, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list leave requests"))
	}
	return c.JSON(http.StatusOK, response.Success(reqs))
}

// CreateLeaveRequest handles POST /api/v1/hr/leave
func (h *HRHandler) CreateLeaveRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user session"))
	}

	var req models.LeaveRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}
	// Always set the staff_id and tenant from the session, never from the body
	req.StaffID = userID
	req.TenantID = tenantOf(c)

	if err := h.hrService.CreateLeaveRequest(tenantDB, &req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusCreated, response.Success(req))
}

// GetLeaveRequest handles GET /api/v1/hr/leave/:id
func (h *HRHandler) GetLeaveRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}

	req, err := h.hrService.GetLeaveRequest(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Leave request not found"))
	}
	return c.JSON(http.StatusOK, response.Success(req))
}

// ApproveLeaveRequest handles POST /api/v1/hr/leave/:id/approve
func (h *HRHandler) ApproveLeaveRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	approverID, _ := uuid.Parse(userIDStr)

	var body struct {
		Comments string `json:"comments"`
	}
	_ = c.Bind(&body)

	if err := h.hrService.ApproveLeaveRequest(tenantDB, id, approverID, body.Comments); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Leave request approved", nil))
}

// RejectLeaveRequest handles POST /api/v1/hr/leave/:id/reject
func (h *HRHandler) RejectLeaveRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	approverID, _ := uuid.Parse(userIDStr)

	var body struct {
		Comments string `json:"comments"`
	}
	_ = c.Bind(&body)

	if err := h.hrService.RejectLeaveRequest(tenantDB, id, approverID, body.Comments); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Leave request rejected", nil))
}

// CancelLeaveRequest handles POST /api/v1/hr/leave/:id/cancel
func (h *HRHandler) CancelLeaveRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	staffID, _ := uuid.Parse(userIDStr)

	if err := h.hrService.CancelLeaveRequest(tenantDB, id, staffID); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Leave request cancelled", nil))
}

// ─── HR Analytics ────────────────────────────────────────────────────────────

// GetAnalytics handles GET /api/v1/hr/analytics
func (h *HRHandler) GetAnalytics(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID, _ := c.Get("tenantID").(string)
	analytics, err := h.hrService.GetAnalytics(tenantDB, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch HR analytics"))
	}

	return c.JSON(http.StatusOK, response.Success(analytics))
}

// SearchUsers handles searching for users by name or email
func (h *HRHandler) SearchUsers(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	q := c.QueryParam("q")
	if len(q) < 2 {
		return c.JSON(http.StatusOK, response.Success([]interface{}{}))
	}

	type UserResult struct {
		ID        string `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Email     string `json:"email"`
	}

	var results []UserResult
	like := "%" + q + "%"
	tenantDB.Model(&models.User{}).
		Select("id, first_name, last_name, email").
		Where("(first_name ILIKE ? OR last_name ILIKE ? OR email ILIKE ?) AND deleted_at IS NULL", like, like, like).
		Limit(10).
		Scan(&results)

	return c.JSON(http.StatusOK, response.Success(results))
}

// ─── Staff Applications ───────────────────────────────────────────────────────

// SubmitApplication handles POST /api/v1/public/hr/applications (no auth required)
func (h *HRHandler) SubmitApplication(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var app models.StaffApplication
	if err := c.Bind(&app); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.hrService.SubmitApplication(tenantDB, &app); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Application submitted successfully. An HR officer will review it shortly.", nil))
}

// ListApplications handles GET /api/v1/hr/applications
func (h *HRHandler) ListApplications(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	apps, err := h.hrService.ListApplications(tenantDB, c.QueryParam("status"))
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list applications"))
	}
	return c.JSON(http.StatusOK, response.Success(apps))
}

// GetApplication handles GET /api/v1/hr/applications/:id
func (h *HRHandler) GetApplication(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}

	app, err := h.hrService.GetApplication(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Application not found"))
	}
	return c.JSON(http.StatusOK, response.Success(app))
}

// ApproveApplication handles POST /api/v1/hr/applications/:id/approve
func (h *HRHandler) ApproveApplication(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	reviewerID, _ := uuid.Parse(userIDStr)

	var body struct {
		TempPassword  string `json:"temp_password"`
		RoleSlug      string `json:"role_slug"`
		ReviewerNotes string `json:"reviewer_notes"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}
	if body.TempPassword == "" {
		return c.JSON(http.StatusBadRequest, response.Error("temp_password is required"))
	}
	if body.RoleSlug == "" {
		// Default to user role if no role provided
		body.RoleSlug = "user"
	}

	result, err := h.hrService.ApproveApplication(tenantDB, id, reviewerID, body.TempPassword, body.RoleSlug, body.ReviewerNotes)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(result))
}

// RejectApplication handles POST /api/v1/hr/applications/:id/reject
func (h *HRHandler) RejectApplication(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}

	userIDStr, _ := c.Get("user_id").(string)
	reviewerID, _ := uuid.Parse(userIDStr)

	var body struct {
		ReviewerNotes string `json:"reviewer_notes"`
	}
	_ = c.Bind(&body)

	if err := h.hrService.RejectApplication(tenantDB, id, reviewerID, body.ReviewerNotes); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Application rejected", nil))
}
