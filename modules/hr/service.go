package hr

import (
	"encoding/json"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PermManageLeave lets a user see and decide every leave request of the tenant.
const PermManageLeave = "hr.leave.manage"

// Actor is the signed-in user an HR call acts for.
type Actor struct {
	TenantID string
	UserID   uuid.UUID
	// ManageLeave is true for holders of hr.leave.manage. Others see only
	// their own leave requests and cannot approve or reject.
	ManageLeave bool
}

// OptionalID is a nullable id in a patch: Set tells whether the field was sent.
type OptionalID struct {
	Set   bool
	Value *uuid.UUID
}

// OptionalTime is a nullable date in a patch: Set tells whether the field was sent.
type OptionalTime struct {
	Set   bool
	Value *time.Time
}

var profileStatuses = map[string]bool{
	string(models.ProfileStatusActive):         true,
	string(models.ProfileStatusInactive):       true,
	string(models.ProfileStatusPendingAccount): true,
}

func checkJSON(s, field string) error {
	if strings.TrimSpace(s) != "" && !json.Valid([]byte(s)) {
		return invalid("%s must be valid JSON", field)
	}
	return nil
}

func checkLen(s string, max int, field string) error {
	if len([]rune(s)) > max {
		return invalid("%s is too long (at most %d characters)", field, max)
	}
	return nil
}

// checkUser makes sure id is a user of the tenant.
func checkUser(db *gorm.DB, tenantID string, id uuid.UUID) error {
	var n int64
	if err := clean(db).Model(&models.User{}).Where("tenant_id = ? AND id = ?", tenantID, id).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return invalid("user_id is not a user of this organisation")
	}
	return nil
}

// ─── Staff profiles ─────────────────────────────────────────────────────────

// StaffFilter narrows the staff list.
type StaffFilter struct {
	DepartmentID   *uuid.UUID
	EmploymentType string
}

// StaffProfileInput is a new staff profile. UserID may be nil for a staff
// member without a system account.
type StaffProfileInput struct {
	UserID            *uuid.UUID
	FullName          string
	Email             string
	ContactNumber     string
	Position          string
	ProfileStatus     string
	NationalID        string
	Gender            string
	DateOfBirth       *time.Time
	EmploymentType    string
	EmploymentNumber  string
	ContractStartDate *time.Time
	ContractEndDate   *time.Time
	SalaryScale       string
	Qualifications    string
	EmergencyContact  string
	IsOnboarded       bool
	OnboardedAt       *time.Time
}

// StaffProfilePatch holds the fields to change; nil or unset fields stay as they are.
type StaffProfilePatch struct {
	UserID            OptionalID
	FullName          *string
	Email             *string
	ContactNumber     *string
	Position          *string
	ProfileStatus     *string
	NationalID        *string
	Gender            *string
	DateOfBirth       OptionalTime
	EmploymentType    *string
	EmploymentNumber  *string
	ContractStartDate OptionalTime
	ContractEndDate   OptionalTime
	SalaryScale       *string
	Qualifications    *string
	EmergencyContact  *string
	IsOnboarded       *bool
	OnboardedAt       OptionalTime
}

const duplicateProfile = "a staff profile with this user, email, national ID or employment number already exists"

// ListStaffProfiles returns the tenant's staff profiles, newest first.
func ListStaffProfiles(db *gorm.DB, tenantID string, f StaffFilter) ([]models.StaffProfile, error) {
	q := clean(db).Model(&models.StaffProfile{}).Preload("User").Preload("User.Department").
		Where("staff_profiles.tenant_id = ?", tenantID)
	if f.DepartmentID != nil {
		// LEFT JOIN so the join itself keeps profiles without an account; the
		// department filter then keeps only staff of that department.
		q = q.Joins("LEFT JOIN users ON users.id = staff_profiles.user_id AND users.tenant_id = staff_profiles.tenant_id").
			Where("users.department_id = ?", *f.DepartmentID)
	}
	if t := strings.TrimSpace(f.EmploymentType); t != "" {
		q = q.Where("staff_profiles.employment_type = ?", t)
	}
	out := []models.StaffProfile{}
	if err := q.Order("staff_profiles.created_at desc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// CreateStaffProfile creates a profile in the tenant. A profile without a user
// is pending_account; a linked one is active unless a status is given.
func CreateStaffProfile(db *gorm.DB, tenantID string, in StaffProfileInput) (*models.StaffProfile, error) {
	if tenantID == "" {
		return nil, invalid("tenant is required")
	}
	if in.UserID != nil && *in.UserID == uuid.Nil {
		in.UserID = nil
	}
	status := strings.TrimSpace(in.ProfileStatus)
	if in.UserID == nil {
		status = string(models.ProfileStatusPendingAccount)
	} else if status == "" {
		status = string(models.ProfileStatusActive)
	}
	if !profileStatuses[status] {
		return nil, invalid("profile_status must be active, inactive or pending_account")
	}
	if err := checkJSON(in.Qualifications, "qualifications"); err != nil {
		return nil, err
	}
	if err := checkJSON(in.EmergencyContact, "emergency_contact"); err != nil {
		return nil, err
	}
	empType := strings.TrimSpace(in.EmploymentType)
	if err := checkLen(empType, 20, "employment_type"); err != nil {
		return nil, err
	}
	if in.UserID != nil {
		if err := checkUser(db, tenantID, *in.UserID); err != nil {
			return nil, err
		}
	}
	p := models.StaffProfile{
		TenantID:          tenantID,
		UserID:            in.UserID,
		FullName:          strings.TrimSpace(in.FullName),
		Email:             strings.TrimSpace(in.Email),
		ContactNumber:     strings.TrimSpace(in.ContactNumber),
		Position:          strings.TrimSpace(in.Position),
		ProfileStatus:     models.ProfileStatus(status),
		NationalID:        strings.TrimSpace(in.NationalID),
		Gender:            strings.TrimSpace(in.Gender),
		DateOfBirth:       in.DateOfBirth,
		EmploymentType:    models.EmploymentType(empType),
		EmploymentNumber:  strings.TrimSpace(in.EmploymentNumber),
		ContractStartDate: in.ContractStartDate,
		ContractEndDate:   in.ContractEndDate,
		SalaryScale:       strings.TrimSpace(in.SalaryScale),
		Qualifications:    in.Qualifications,
		EmergencyContact:  in.EmergencyContact,
		IsOnboarded:       in.IsOnboarded,
		OnboardedAt:       in.OnboardedAt,
	}
	if err := clean(db).Create(&p).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, conflict(duplicateProfile)
		}
		return nil, err
	}
	return &p, nil
}

// GetStaffProfile returns one profile of the tenant with its user.
func GetStaffProfile(db *gorm.DB, tenantID string, id uuid.UUID) (*models.StaffProfile, error) {
	var p models.StaffProfile
	if err := clean(db).Preload("User").Preload("User.Department").
		Where("tenant_id = ? AND id = ?", tenantID, id).First(&p).Error; err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// GetStaffProfileByUser returns the profile linked to a user of the tenant.
func GetStaffProfileByUser(db *gorm.DB, tenantID string, userID uuid.UUID) (*models.StaffProfile, error) {
	var p models.StaffProfile
	if err := clean(db).Preload("User").Preload("User.Department").
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&p).Error; err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// UpdateStaffProfile changes the fields set in p. The tenant and id never change.
func UpdateStaffProfile(db *gorm.DB, tenantID string, id uuid.UUID, p StaffProfilePatch) error {
	upd := map[string]interface{}{}
	text := func(col string, v *string, max int) error {
		if v == nil {
			return nil
		}
		s := strings.TrimSpace(*v)
		if max > 0 {
			if err := checkLen(s, max, col); err != nil {
				return err
			}
		}
		upd[col] = s
		return nil
	}
	for _, f := range []struct {
		col string
		v   *string
		max int
	}{
		{"full_name", p.FullName, 0}, {"email", p.Email, 0}, {"contact_number", p.ContactNumber, 0},
		{"position", p.Position, 0}, {"national_id", p.NationalID, 0}, {"gender", p.Gender, 0},
		{"employment_type", p.EmploymentType, 20}, {"employment_number", p.EmploymentNumber, 0},
		{"salary_scale", p.SalaryScale, 0},
	} {
		if err := text(f.col, f.v, f.max); err != nil {
			return err
		}
	}
	if p.ProfileStatus != nil {
		s := strings.TrimSpace(*p.ProfileStatus)
		if !profileStatuses[s] {
			return invalid("profile_status must be active, inactive or pending_account")
		}
		upd["profile_status"] = s
	}
	for col, v := range map[string]*string{"qualifications": p.Qualifications, "emergency_contact": p.EmergencyContact} {
		if v == nil {
			continue
		}
		if err := checkJSON(*v, col); err != nil {
			return err
		}
		if strings.TrimSpace(*v) == "" {
			if col == "qualifications" {
				upd[col] = "[]"
			} else {
				upd[col] = "{}"
			}
			continue
		}
		upd[col] = *v
	}
	for col, v := range map[string]OptionalTime{
		"date_of_birth": p.DateOfBirth, "contract_start_date": p.ContractStartDate,
		"contract_end_date": p.ContractEndDate, "onboarded_at": p.OnboardedAt,
	} {
		if v.Set {
			upd[col] = v.Value
		}
	}
	if p.IsOnboarded != nil {
		upd["is_onboarded"] = *p.IsOnboarded
	}
	if p.UserID.Set {
		v := p.UserID.Value
		if v != nil && *v == uuid.Nil {
			v = nil
		}
		if v != nil {
			if err := checkUser(db, tenantID, *v); err != nil {
				return err
			}
		}
		upd["user_id"] = v
	}
	if len(upd) == 0 {
		_, err := GetStaffProfile(db, tenantID, id)
		return err
	}
	res := clean(db).Model(&models.StaffProfile{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(upd)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			return conflict(duplicateProfile)
		}
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── Leave requests ─────────────────────────────────────────────────────────

// LeaveFilter narrows the leave list.
type LeaveFilter struct {
	Status    string
	LeaveType string
}

// LeaveInput is a new leave request. The staff member is always the actor.
type LeaveInput struct {
	LeaveType       string
	StartDate       time.Time
	EndDate         time.Time
	TotalDays       int
	Reason          string
	SupportingDocID *uuid.UUID
}

// leaveScope limits a query on leave_requests to what the actor may see.
func (a Actor) leaveScope(q *gorm.DB) *gorm.DB {
	q = q.Where("leave_requests.tenant_id = ?", a.TenantID)
	if !a.ManageLeave {
		q = q.Where("leave_requests.staff_id = ?", a.UserID)
	}
	return q
}

// CreateLeaveRequest submits a pending leave request for the actor.
func CreateLeaveRequest(db *gorm.DB, a Actor, in LeaveInput) (*models.LeaveRequest, error) {
	if a.TenantID == "" {
		return nil, invalid("tenant is required")
	}
	if a.UserID == uuid.Nil {
		return nil, invalid("staff_id is required")
	}
	if in.StartDate.IsZero() || in.EndDate.IsZero() {
		return nil, invalid("start_date and end_date are required")
	}
	if in.EndDate.Before(in.StartDate) {
		return nil, invalid("end_date cannot be before start_date")
	}
	leaveType := strings.TrimSpace(in.LeaveType)
	if leaveType == "" {
		return nil, invalid("leave_type is required")
	}
	if err := checkLen(leaveType, 20, "leave_type"); err != nil {
		return nil, err
	}
	if in.TotalDays < 0 {
		return nil, invalid("total_days cannot be negative")
	}
	if in.TotalDays == 0 {
		in.TotalDays = int(in.EndDate.Sub(in.StartDate).Hours()/24) + 1
	}
	if in.SupportingDocID != nil && *in.SupportingDocID == uuid.Nil {
		in.SupportingDocID = nil
	}
	if in.SupportingDocID != nil {
		var n int64
		if err := clean(db).Model(&models.Document{}).Where("tenant_id = ? AND id = ?", a.TenantID, *in.SupportingDocID).Count(&n).Error; err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, invalid("supporting_doc_id is not a document of this organisation")
		}
	}
	r := models.LeaveRequest{
		StaffID:         a.UserID,
		LeaveType:       models.LeaveType(leaveType),
		StartDate:       in.StartDate,
		EndDate:         in.EndDate,
		TotalDays:       in.TotalDays,
		Reason:          strings.TrimSpace(in.Reason),
		SupportingDocID: in.SupportingDocID,
		Status:          models.LeaveStatusPending,
	}
	r.TenantID = a.TenantID
	if err := clean(db).Create(&r).Error; err != nil {
		return nil, err
	}
	return &r, nil
}

// ListLeaveRequests returns the leave requests the actor may see, newest first.
func ListLeaveRequests(db *gorm.DB, a Actor, f LeaveFilter) ([]models.LeaveRequest, error) {
	q := a.leaveScope(clean(db).Model(&models.LeaveRequest{}).Preload("Staff").Preload("ApprovedBy"))
	if s := strings.TrimSpace(f.Status); s != "" {
		q = q.Where("leave_requests.status = ?", s)
	}
	if t := strings.TrimSpace(f.LeaveType); t != "" {
		q = q.Where("leave_requests.leave_type = ?", t)
	}
	out := []models.LeaveRequest{}
	if err := q.Order("leave_requests.created_at desc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// GetLeaveRequest returns one leave request the actor may see.
func GetLeaveRequest(db *gorm.DB, a Actor, id uuid.UUID) (*models.LeaveRequest, error) {
	var r models.LeaveRequest
	q := a.leaveScope(clean(db).Preload("Staff").Preload("ApprovedBy").Preload("SupportingDoc"))
	if err := q.Where("leave_requests.id = ?", id).First(&r).Error; err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// ApproveLeaveRequest approves a pending leave request.
func ApproveLeaveRequest(db *gorm.DB, a Actor, id uuid.UUID, comments string) error {
	return decideLeave(db, a, id, models.LeaveStatusApproved, "approved", comments)
}

// RejectLeaveRequest rejects a pending leave request.
func RejectLeaveRequest(db *gorm.DB, a Actor, id uuid.UUID, comments string) error {
	return decideLeave(db, a, id, models.LeaveStatusRejected, "rejected", comments)
}

func decideLeave(db *gorm.DB, a Actor, id uuid.UUID, to models.LeaveStatus, verb, comments string) error {
	if !a.ManageLeave {
		return forbidden("you cannot decide leave requests")
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var r models.LeaveRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&r).Error; err != nil {
			return notFound(err)
		}
		if r.Status != models.LeaveStatusPending {
			return invalid("only pending leave requests can be %s", verb)
		}
		return tx.Model(&models.LeaveRequest{}).Where("tenant_id = ? AND id = ?", a.TenantID, id).Updates(map[string]interface{}{
			"status":            to,
			"approved_by_id":    a.UserID,
			"approved_at":       time.Now(),
			"approver_comments": strings.TrimSpace(comments),
		}).Error
	})
}

// CancelLeaveRequest lets staff cancel their own pending request.
func CancelLeaveRequest(db *gorm.DB, a Actor, id uuid.UUID) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var r models.LeaveRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&r).Error; err != nil {
			return notFound(err)
		}
		if r.StaffID != a.UserID {
			return forbidden("you can only cancel your own leave requests")
		}
		if r.Status != models.LeaveStatusPending {
			return invalid("only pending leave requests can be cancelled")
		}
		return tx.Model(&models.LeaveRequest{}).Where("tenant_id = ? AND id = ?", a.TenantID, id).
			Update("status", models.LeaveStatusCancelled).Error
	})
}

// ─── Analytics and user search ──────────────────────────────────────────────

// GetAnalytics computes the tenant's HR figures.
func GetAnalytics(db *gorm.DB, tenantID string) (*models.HRAnalytics, error) {
	out := &models.HRAnalytics{
		StaffByDepartment:     []models.DeptHeadcount{},
		StaffByEmploymentType: []models.EmploymentTypeSplit{},
		LeaveByStatus:         []models.LeaveStatusCount{},
		LeaveByType:           []models.LeaveTypeCount{},
	}
	q := clean(db)
	now := time.Now()
	steps := []func() error{
		func() error {
			return q.Model(&models.User{}).Where("tenant_id = ? AND account_type = ?", tenantID, models.AccountTypeStaff).Count(&out.TotalStaff).Error
		},
		func() error {
			return q.Model(&models.User{}).Where("tenant_id = ? AND account_type = ? AND is_active = true", tenantID, models.AccountTypeStaff).Count(&out.ActiveStaff).Error
		},
		func() error {
			return q.Raw(`SELECT d.id AS department_id, d.name AS department_name, COUNT(u.id) AS count
				FROM users u JOIN departments d ON d.id = u.department_id
				WHERE u.account_type = 'staff' AND u.deleted_at IS NULL AND d.deleted_at IS NULL AND u.tenant_id = ? AND d.tenant_id = ?
				GROUP BY d.id, d.name ORDER BY count DESC`, tenantID, tenantID).Scan(&out.StaffByDepartment).Error
		},
		func() error {
			return q.Raw(`SELECT employment_type, COUNT(*) AS count FROM staff_profiles
				WHERE deleted_at IS NULL AND tenant_id = ? GROUP BY employment_type`, tenantID).Scan(&out.StaffByEmploymentType).Error
		},
		func() error {
			return q.Raw(`SELECT status, COUNT(*) AS count FROM leave_requests
				WHERE deleted_at IS NULL AND tenant_id = ? GROUP BY status`, tenantID).Scan(&out.LeaveByStatus).Error
		},
		func() error {
			return q.Raw(`SELECT leave_type, COUNT(*) AS count FROM leave_requests
				WHERE deleted_at IS NULL AND tenant_id = ? GROUP BY leave_type`, tenantID).Scan(&out.LeaveByType).Error
		},
	}
	for days, dst := range map[int]*int64{30: &out.ContractsExpiringIn30, 60: &out.ContractsExpiringIn60, 90: &out.ContractsExpiringIn90} {
		days, dst := days, dst
		steps = append(steps, func() error {
			return q.Model(&models.StaffProfile{}).
				Where("tenant_id = ? AND contract_end_date IS NOT NULL AND contract_end_date BETWEEN ? AND ?", tenantID, now, now.AddDate(0, 0, days)).
				Count(dst).Error
		})
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UserResult is one user found by SearchUsers.
type UserResult struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
}

// likePattern escapes LIKE wildcards so the text is matched as typed.
func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// SearchUsers finds up to 10 users of the tenant by name or email. Fewer than
// two characters return nothing.
func SearchUsers(db *gorm.DB, tenantID, text string) ([]UserResult, error) {
	out := []UserResult{}
	text = strings.TrimSpace(text)
	if len([]rune(text)) < 2 {
		return out, nil
	}
	like := likePattern(text)
	err := clean(db).Model(&models.User{}).
		Select("id, first_name, last_name, email").
		Where("tenant_id = ? AND (first_name ILIKE ? OR last_name ILIKE ? OR email ILIKE ?)", tenantID, like, like, like).
		Order("first_name, last_name").Limit(10).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ─── Staff applications ─────────────────────────────────────────────────────

// ApplicationInput is a self-onboarding application.
type ApplicationInput struct {
	FirstName        string
	LastName         string
	Email            string
	NationalID       string
	ContactNumber    string
	Gender           string
	DateOfBirth      *time.Time
	DepartmentID     *uuid.UUID
	Position         string
	EmploymentType   string
	EmploymentNumber string
	SalaryScale      string
	Qualifications   string
	SupportingDocs   string
	ReasonForJoining string
}

// ApprovalInput is what HR gives when approving an application.
type ApprovalInput struct {
	TempPassword  string
	RoleSlug      string
	ReviewerNotes string
}

// ApproveApplicationResult returns the temp password once to the HR officer.
type ApproveApplicationResult struct {
	User         *models.User         `json:"user"`
	StaffProfile *models.StaffProfile `json:"staff_profile"`
	TempPassword string               `json:"temp_password"`
}

// SubmitApplication records a pending application in the tenant.
func SubmitApplication(db *gorm.DB, tenantID string, in ApplicationInput) (*models.StaffApplication, error) {
	if tenantID == "" {
		return nil, invalid("tenant is required")
	}
	email := strings.TrimSpace(in.Email)
	if email == "" {
		return nil, invalid("email is required")
	}
	first, last := strings.TrimSpace(in.FirstName), strings.TrimSpace(in.LastName)
	if first == "" || last == "" {
		return nil, invalid("first_name and last_name are required")
	}
	if err := checkJSON(in.Qualifications, "qualifications"); err != nil {
		return nil, err
	}
	if err := checkJSON(in.SupportingDocs, "supporting_docs"); err != nil {
		return nil, err
	}
	empType := strings.TrimSpace(in.EmploymentType)
	if err := checkLen(empType, 20, "employment_type"); err != nil {
		return nil, err
	}
	if in.DepartmentID != nil && *in.DepartmentID == uuid.Nil {
		in.DepartmentID = nil
	}
	q := clean(db)
	if in.DepartmentID != nil {
		var n int64
		if err := q.Model(&models.Department{}).Where("tenant_id = ? AND id = ?", tenantID, *in.DepartmentID).Count(&n).Error; err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, invalid("department_id is not a department of this organisation")
		}
	}
	var pending int64
	if err := q.Model(&models.StaffApplication{}).
		Where("tenant_id = ? AND email = ? AND status = ?", tenantID, email, models.ApplicationStatusPending).
		Count(&pending).Error; err != nil {
		return nil, err
	}
	if pending > 0 {
		return nil, conflict("a pending application already exists for this email address")
	}
	app := models.StaffApplication{
		TenantID:         tenantID,
		FirstName:        first,
		LastName:         last,
		Email:            email,
		NationalID:       strings.TrimSpace(in.NationalID),
		ContactNumber:    strings.TrimSpace(in.ContactNumber),
		Gender:           strings.TrimSpace(in.Gender),
		DateOfBirth:      in.DateOfBirth,
		DepartmentID:     in.DepartmentID,
		Position:         strings.TrimSpace(in.Position),
		EmploymentType:   models.EmploymentType(empType),
		EmploymentNumber: strings.TrimSpace(in.EmploymentNumber),
		SalaryScale:      strings.TrimSpace(in.SalaryScale),
		Qualifications:   in.Qualifications,
		SupportingDocs:   in.SupportingDocs,
		ReasonForJoining: strings.TrimSpace(in.ReasonForJoining),
		Status:           models.ApplicationStatusPending,
	}
	if err := q.Create(&app).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, conflict("an application already exists for this email address")
		}
		return nil, err
	}
	return &app, nil
}

// ListApplications returns the tenant's applications, newest first.
func ListApplications(db *gorm.DB, tenantID, status string) ([]models.StaffApplication, error) {
	q := clean(db).Preload("Department").Preload("ReviewedBy").Where("tenant_id = ?", tenantID)
	if s := strings.TrimSpace(status); s != "" {
		q = q.Where("status = ?", s)
	}
	out := []models.StaffApplication{}
	if err := q.Order("created_at desc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// GetApplication returns one application of the tenant.
func GetApplication(db *gorm.DB, tenantID string, id uuid.UUID) (*models.StaffApplication, error) {
	var app models.StaffApplication
	if err := clean(db).Preload("Department").Preload("ReviewedBy").
		Where("tenant_id = ? AND id = ?", tenantID, id).First(&app).Error; err != nil {
		return nil, notFound(err)
	}
	return &app, nil
}

// ApproveApplication creates the user in the actor's tenant, links an offline
// profile with the same email or creates one, and marks the application approved.
func ApproveApplication(db *gorm.DB, a Actor, id uuid.UUID, in ApprovalInput) (*ApproveApplicationResult, error) {
	if in.TempPassword == "" {
		return nil, invalid("temp_password is required")
	}
	role := strings.TrimSpace(in.RoleSlug)
	if role == "" {
		role = "user"
	}
	var result ApproveApplicationResult
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		var app models.StaffApplication
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&app).Error; err != nil {
			return notFound(err)
		}
		if app.Status != models.ApplicationStatusPending {
			return invalid("only pending applications can be approved")
		}
		var n int64
		if err := tx.Model(&models.Role{}).Where("tenant_id = ? AND slug = ?", a.TenantID, role).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return invalid("role %q does not exist", role)
		}
		if err := tx.Model(&models.User{}).Where("tenant_id = ? AND email = ?", a.TenantID, app.Email).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return conflict("a user account already exists for this email address")
		}
		hashed, err := bcrypt.GenerateFromPassword([]byte(in.TempPassword), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		user := &models.User{
			TenantID:      a.TenantID,
			Email:         app.Email,
			PasswordHash:  string(hashed),
			AccountType:   models.AccountTypeStaff,
			FirstName:     app.FirstName,
			LastName:      app.LastName,
			ContactNumber: app.ContactNumber,
			Position:      app.Position,
			DepartmentID:  app.DepartmentID,
			RoleSlug:      role,
			IsActive:      true,
			IsVerified:    true,
		}
		if err := tx.Create(user).Error; err != nil {
			if isUniqueViolation(err) {
				return conflict("a user account already exists for this email address")
			}
			return err
		}

		now := time.Now()
		fullName := app.FirstName + " " + app.LastName
		var profile models.StaffProfile
		err = tx.Where("tenant_id = ? AND email = ? AND user_id IS NULL", a.TenantID, app.Email).First(&profile).Error
		switch {
		case err == nil:
			if err := tx.Model(&models.StaffProfile{}).Where("tenant_id = ? AND id = ?", a.TenantID, profile.ID).Updates(map[string]interface{}{
				"user_id":        user.ID,
				"profile_status": models.ProfileStatusActive,
				"full_name":      fullName,
				"is_onboarded":   true,
				"onboarded_at":   now,
			}).Error; err != nil {
				return err
			}
			if err := tx.Where("tenant_id = ? AND id = ?", a.TenantID, profile.ID).First(&profile).Error; err != nil {
				return err
			}
		case notFound(err) == ErrNotFound:
			profile = models.StaffProfile{
				TenantID:         a.TenantID,
				UserID:           &user.ID,
				FullName:         fullName,
				Email:            app.Email,
				ContactNumber:    app.ContactNumber,
				Position:         app.Position,
				ProfileStatus:    models.ProfileStatusActive,
				NationalID:       app.NationalID,
				Gender:           app.Gender,
				DateOfBirth:      app.DateOfBirth,
				EmploymentType:   app.EmploymentType,
				EmploymentNumber: app.EmploymentNumber,
				SalaryScale:      app.SalaryScale,
				Qualifications:   app.Qualifications,
				IsOnboarded:      true,
				OnboardedAt:      &now,
			}
			if err := tx.Create(&profile).Error; err != nil {
				if isUniqueViolation(err) {
					return conflict(duplicateProfile)
				}
				return err
			}
		default:
			return err
		}

		if err := tx.Model(&models.StaffApplication{}).Where("tenant_id = ? AND id = ?", a.TenantID, app.ID).Updates(map[string]interface{}{
			"status":         models.ApplicationStatusApproved,
			"reviewed_by_id": a.UserID,
			"reviewed_at":    now,
			"reviewer_notes": strings.TrimSpace(in.ReviewerNotes),
		}).Error; err != nil {
			return err
		}
		user.PasswordHash = ""
		result = ApproveApplicationResult{User: user, StaffProfile: &profile, TempPassword: in.TempPassword}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// RejectApplication rejects a pending application.
func RejectApplication(db *gorm.DB, a Actor, id uuid.UUID, notes string) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var app models.StaffApplication
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&app).Error; err != nil {
			return notFound(err)
		}
		if app.Status != models.ApplicationStatusPending {
			return invalid("only pending applications can be rejected")
		}
		return tx.Model(&models.StaffApplication{}).Where("tenant_id = ? AND id = ?", a.TenantID, id).Updates(map[string]interface{}{
			"status":         models.ApplicationStatusRejected,
			"reviewed_by_id": a.UserID,
			"reviewed_at":    time.Now(),
			"reviewer_notes": strings.TrimSpace(notes),
		}).Error
	})
}
