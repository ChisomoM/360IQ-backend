package hr

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"backend/pkg/response"
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct{}

var _ Handler = (*handler)(nil)

// ---- request context ----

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

func sessionUser(c echo.Context) (uuid.UUID, bool) {
	s, _ := c.Get("user_id").(string)
	id, err := uuid.Parse(s)
	return id, err == nil && id != uuid.Nil
}

func badSession(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Invalid user session"))
}

// actor builds the Actor; withLeave also resolves hr.leave.manage.
func actor(c echo.Context, db *gorm.DB, tenantID string, withLeave bool) (Actor, bool) {
	uid, ok := sessionUser(c)
	if !ok {
		return Actor{}, false
	}
	a := Actor{TenantID: tenantID, UserID: uid}
	if withLeave {
		a.ManageLeave, _ = services.NewRBACService().HasPermission(db, tenantID, uid, PermManageLeave)
	}
	return a, true
}

// fail maps service errors to HTTP answers. notFoundMsg and internalMsg keep
// the messages the frontend already shows.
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
	c.Logger().Errorf("hr: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error(internalMsg))
}

func badBody(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
}

// decode reads a JSON body into v. An empty body leaves v as it is.
func decode(c echo.Context, v interface{}) error {
	err := json.NewDecoder(io.LimitReader(c.Request().Body, 1<<20)).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func pathID(c echo.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	return id, err == nil
}

// ---- staff profiles ----

// staffProfileRequest is the body of POST /hr/staff: the profile's own fields.
type staffProfileRequest struct {
	UserID            *uuid.UUID `json:"user_id"`
	FullName          string     `json:"full_name"`
	Email             string     `json:"email"`
	ContactNumber     string     `json:"contact_number"`
	Position          string     `json:"position"`
	ProfileStatus     string     `json:"profile_status"`
	NationalID        string     `json:"national_id"`
	Gender            string     `json:"gender"`
	DateOfBirth       *time.Time `json:"date_of_birth"`
	EmploymentType    string     `json:"employment_type"`
	EmploymentNumber  string     `json:"employment_number"`
	ContractStartDate *time.Time `json:"contract_start_date"`
	ContractEndDate   *time.Time `json:"contract_end_date"`
	SalaryScale       string     `json:"salary_scale"`
	Qualifications    string     `json:"qualifications"`
	EmergencyContact  string     `json:"emergency_contact"`
	IsOnboarded       bool       `json:"is_onboarded"`
	OnboardedAt       *time.Time `json:"onboarded_at"`
}

func (h *handler) ListStaffProfiles(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	f := StaffFilter{EmploymentType: c.QueryParam("employment_type")}
	if s := strings.TrimSpace(c.QueryParam("department_id")); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
		}
		f.DepartmentID = &id
	}
	profiles, err := ListStaffProfiles(db, tenantID, f)
	if err != nil {
		return fail(c, err, "", "Failed to list staff profiles")
	}
	return c.JSON(http.StatusOK, response.Success(profiles))
}

func (h *handler) CreateStaffProfile(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	var req staffProfileRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	p, err := CreateStaffProfile(db, tenantID, StaffProfileInput(req))
	if err != nil {
		return fail(c, err, "", "Failed to create staff profile")
	}
	return c.JSON(http.StatusCreated, response.Success(p))
}

func (h *handler) GetStaffProfile(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid staff profile ID"))
	}
	p, err := GetStaffProfile(db, tenantID, id)
	if err != nil {
		return fail(c, err, "Staff profile not found", "Failed to fetch staff profile")
	}
	return c.JSON(http.StatusOK, response.Success(p))
}

func (h *handler) GetMyStaffProfile(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	uid, ok := sessionUser(c)
	if !ok {
		return badSession(c)
	}
	p, err := GetStaffProfileByUser(db, tenantID, uid)
	if err != nil {
		return fail(c, err, "Staff profile not found", "Failed to fetch staff profile")
	}
	return c.JSON(http.StatusOK, response.Success(p))
}

func (h *handler) UpdateStaffProfile(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid staff profile ID"))
	}
	raw := map[string]json.RawMessage{}
	if err := decode(c, &raw); err != nil {
		return badBody(c)
	}
	p, err := parseProfilePatch(raw)
	if err != nil {
		return fail(c, err, "", "Failed to update staff profile")
	}
	if err := UpdateStaffProfile(db, tenantID, id, p); err != nil {
		return fail(c, err, "Staff profile not found", "Failed to update staff profile")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Staff profile updated", nil))
}

func isNull(r json.RawMessage) bool { return strings.TrimSpace(string(r)) == "null" }

// parseProfilePatch reads the editable fields of a PATCH body. Read-only
// fields (id, tenant_id, timestamps, user) and unknown keys are ignored.
func parseProfilePatch(raw map[string]json.RawMessage) (StaffProfilePatch, error) {
	var p StaffProfilePatch
	strs := map[string]**string{
		"full_name": &p.FullName, "email": &p.Email, "contact_number": &p.ContactNumber, "position": &p.Position,
		"profile_status": &p.ProfileStatus, "national_id": &p.NationalID, "gender": &p.Gender,
		"employment_type": &p.EmploymentType, "employment_number": &p.EmploymentNumber,
		"salary_scale": &p.SalaryScale, "qualifications": &p.Qualifications, "emergency_contact": &p.EmergencyContact,
	}
	times := map[string]*OptionalTime{
		"date_of_birth": &p.DateOfBirth, "contract_start_date": &p.ContractStartDate,
		"contract_end_date": &p.ContractEndDate, "onboarded_at": &p.OnboardedAt,
	}
	for k, v := range raw {
		if dst, ok := strs[k]; ok {
			s := ""
			if !isNull(v) {
				if err := json.Unmarshal(v, &s); err != nil {
					return p, invalid("%s must be text", k)
				}
			}
			*dst = &s
			continue
		}
		if dst, ok := times[k]; ok {
			dst.Set = true
			if !isNull(v) {
				var t time.Time
				if err := json.Unmarshal(v, &t); err != nil {
					return p, invalid("%s must be a date and time (RFC 3339)", k)
				}
				dst.Value = &t
			}
			continue
		}
		switch k {
		case "user_id":
			p.UserID.Set = true
			if !isNull(v) {
				var s string
				if err := json.Unmarshal(v, &s); err != nil {
					return p, invalid("invalid user_id")
				}
				if s = strings.TrimSpace(s); s != "" {
					id, err := uuid.Parse(s)
					if err != nil {
						return p, invalid("invalid user_id")
					}
					p.UserID.Value = &id
				}
			}
		case "is_onboarded":
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				return p, invalid("is_onboarded must be true or false")
			}
			p.IsOnboarded = &b
		}
	}
	return p, nil
}

// ---- leave requests ----

type leaveRequest struct {
	LeaveType       string     `json:"leave_type"`
	StartDate       time.Time  `json:"start_date"`
	EndDate         time.Time  `json:"end_date"`
	TotalDays       int        `json:"total_days"`
	Reason          string     `json:"reason"`
	SupportingDocID *uuid.UUID `json:"supporting_doc_id"`
}

type commentsRequest struct {
	Comments string `json:"comments"`
}

func (h *handler) ListLeaveRequests(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	a, ok := actor(c, db, tenantID, true)
	if !ok {
		return badSession(c)
	}
	reqs, err := ListLeaveRequests(db, a, LeaveFilter{Status: c.QueryParam("status"), LeaveType: c.QueryParam("leave_type")})
	if err != nil {
		return fail(c, err, "", "Failed to list leave requests")
	}
	return c.JSON(http.StatusOK, response.Success(reqs))
}

func (h *handler) CreateLeaveRequest(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	a, ok := actor(c, db, tenantID, false)
	if !ok {
		return badSession(c)
	}
	var req leaveRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	r, err := CreateLeaveRequest(db, a, LeaveInput(req))
	if err != nil {
		return fail(c, err, "", "Failed to create leave request")
	}
	return c.JSON(http.StatusCreated, response.Success(r))
}

func (h *handler) GetLeaveRequest(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}
	a, ok := actor(c, db, tenantID, true)
	if !ok {
		return badSession(c)
	}
	r, err := GetLeaveRequest(db, a, id)
	if err != nil {
		return fail(c, err, "Leave request not found", "Failed to fetch leave request")
	}
	return c.JSON(http.StatusOK, response.Success(r))
}

func (h *handler) decide(c echo.Context, fn func(*gorm.DB, Actor, uuid.UUID, string) error, done string) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}
	a, ok := actor(c, db, tenantID, true)
	if !ok {
		return badSession(c)
	}
	var body commentsRequest
	if err := decode(c, &body); err != nil {
		return badBody(c)
	}
	if err := fn(db, a, id, body.Comments); err != nil {
		return fail(c, err, "Leave request not found", "Failed to update leave request")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage(done, nil))
}

func (h *handler) ApproveLeaveRequest(c echo.Context) error {
	return h.decide(c, ApproveLeaveRequest, "Leave request approved")
}

func (h *handler) RejectLeaveRequest(c echo.Context) error {
	return h.decide(c, RejectLeaveRequest, "Leave request rejected")
}

func (h *handler) CancelLeaveRequest(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid leave request ID"))
	}
	a, ok := actor(c, db, tenantID, false)
	if !ok {
		return badSession(c)
	}
	if err := CancelLeaveRequest(db, a, id); err != nil {
		return fail(c, err, "Leave request not found", "Failed to cancel leave request")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Leave request cancelled", nil))
}

// ---- analytics and user search ----

func (h *handler) GetAnalytics(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	out, err := GetAnalytics(db, tenantID)
	if err != nil {
		return fail(c, err, "", "Failed to fetch HR analytics")
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

func (h *handler) SearchUsers(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	out, err := SearchUsers(db, tenantID, c.QueryParam("q"))
	if err != nil {
		return fail(c, err, "", "Failed to search users")
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// ---- staff applications ----

type applicationRequest struct {
	FirstName        string     `json:"first_name"`
	LastName         string     `json:"last_name"`
	Email            string     `json:"email"`
	NationalID       string     `json:"national_id"`
	ContactNumber    string     `json:"contact_number"`
	Gender           string     `json:"gender"`
	DateOfBirth      *time.Time `json:"date_of_birth"`
	DepartmentID     *uuid.UUID `json:"department_id"`
	Position         string     `json:"position"`
	EmploymentType   string     `json:"employment_type"`
	EmploymentNumber string     `json:"employment_number"`
	SalaryScale      string     `json:"salary_scale"`
	Qualifications   string     `json:"qualifications"`
	SupportingDocs   string     `json:"supporting_docs"`
	ReasonForJoining string     `json:"reason_for_joining"`
}

type approvalRequest struct {
	TempPassword  string `json:"temp_password"`
	RoleSlug      string `json:"role_slug"`
	ReviewerNotes string `json:"reviewer_notes"`
}

type rejectionRequest struct {
	ReviewerNotes string `json:"reviewer_notes"`
}

// SubmitApplication serves the public portal. The application is saved in the
// tenant of the request context; without one there is nothing to save it in.
func (h *handler) SubmitApplication(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	var req applicationRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	if _, err := SubmitApplication(db, tenantID, ApplicationInput(req)); err != nil {
		return fail(c, err, "", "Failed to submit application")
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Application submitted successfully. An HR officer will review it shortly.", nil))
}

func (h *handler) ListApplications(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	apps, err := ListApplications(db, tenantID, c.QueryParam("status"))
	if err != nil {
		return fail(c, err, "", "Failed to list applications")
	}
	return c.JSON(http.StatusOK, response.Success(apps))
}

func (h *handler) GetApplication(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}
	app, err := GetApplication(db, tenantID, id)
	if err != nil {
		return fail(c, err, "Application not found", "Failed to fetch application")
	}
	return c.JSON(http.StatusOK, response.Success(app))
}

func (h *handler) ApproveApplication(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}
	a, ok := actor(c, db, tenantID, false)
	if !ok {
		return badSession(c)
	}
	var req approvalRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	res, err := ApproveApplication(db, a, id, ApprovalInput(req))
	if err != nil {
		return fail(c, err, "Application not found", "Failed to approve application")
	}
	return c.JSON(http.StatusOK, response.Success(res))
}

func (h *handler) RejectApplication(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := pathID(c)
	if !ok {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid application ID"))
	}
	a, ok := actor(c, db, tenantID, false)
	if !ok {
		return badSession(c)
	}
	var req rejectionRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	if err := RejectApplication(db, a, id, req.ReviewerNotes); err != nil {
		return fail(c, err, "Application not found", "Failed to reject application")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Application rejected", nil))
}
