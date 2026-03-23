package services

import (
	"backend/models"
	"backend/utils"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type HRService struct{}

func NewHRService() *HRService {
	return &HRService{}
}

// ─── Staff Profiles ──────────────────────────────────────────────────────────

// CreateStaffProfile creates a new HR profile.
// UserID may be nil when creating an offline profile for a staff member without a system account.
func (s *HRService) CreateStaffProfile(db *gorm.DB, profile *models.StaffProfile) error {
	// Normalise zero-value UUID pointers to nil
	if profile.UserID != nil && *profile.UserID == uuid.Nil {
		profile.UserID = nil
	}
	// Derive profile status from linkage
	if profile.UserID == nil {
		profile.ProfileStatus = models.ProfileStatusPendingAccount
	} else if profile.ProfileStatus == "" {
		profile.ProfileStatus = models.ProfileStatusActive
	}
	return db.Create(profile).Error
}

// GetStaffProfile retrieves a staff profile by its own ID
func (s *HRService) GetStaffProfile(db *gorm.DB, id uuid.UUID) (*models.StaffProfile, error) {
	var profile models.StaffProfile
	if err := db.Preload("User").Preload("User.Department").First(&profile, id).Error; err != nil {
		return nil, err
	}
	return &profile, nil
}

// GetStaffProfileByUserID retrieves the HR profile belonging to a specific user
func (s *HRService) GetStaffProfileByUserID(db *gorm.DB, userID uuid.UUID) (*models.StaffProfile, error) {
	var profile models.StaffProfile
	if err := db.Preload("User").Preload("User.Department").
		Where("user_id = ?", userID).First(&profile).Error; err != nil {
		return nil, err
	}
	return &profile, nil
}

// ListStaffProfiles returns staff profiles with optional filters
func (s *HRService) ListStaffProfiles(db *gorm.DB, filters map[string]interface{}) ([]models.StaffProfile, error) {
	var profiles []models.StaffProfile
	query := db.Preload("User").Preload("User.Department")

	if deptID, ok := filters["department_id"]; ok && deptID != "" {
		// LEFT JOIN so offline profiles (user_id IS NULL) are still returned
		query = query.Joins("LEFT JOIN users ON users.id = staff_profiles.user_id").
			Where("users.department_id = ?", deptID)
	}
	if empType, ok := filters["employment_type"]; ok && empType != "" {
		query = query.Where("employment_type = ?", empType)
	}
	if isOnboarded, ok := filters["is_onboarded"]; ok {
		query = query.Where("is_onboarded = ?", isOnboarded)
	}

	if err := query.Order("created_at desc").Find(&profiles).Error; err != nil {
		return nil, err
	}
	return profiles, nil
}

// UpdateStaffProfile updates fields on an existing staff profile
func (s *HRService) UpdateStaffProfile(db *gorm.DB, id uuid.UUID, updates map[string]interface{}) error {
	return db.Model(&models.StaffProfile{}).Where("id = ?", id).Updates(updates).Error
}

// ─── Leave Requests ──────────────────────────────────────────────────────────

// CreateLeaveRequest submits a new leave request
func (s *HRService) CreateLeaveRequest(db *gorm.DB, req *models.LeaveRequest) error {
	if req.StaffID == uuid.Nil {
		return errors.New("staff_id is required")
	}
	if req.StartDate.IsZero() || req.EndDate.IsZero() {
		return errors.New("start_date and end_date are required")
	}
	if req.EndDate.Before(req.StartDate) {
		return errors.New("end_date cannot be before start_date")
	}
	if req.LeaveType == "" {
		return errors.New("leave_type is required")
	}

	// Calculate total_days if not provided
	if req.TotalDays == 0 {
		req.TotalDays = int(req.EndDate.Sub(req.StartDate).Hours()/24) + 1
	}

	req.Status = models.LeaveStatusPending
	return db.Create(req).Error
}

// GetLeaveRequest retrieves a single leave request by ID
func (s *HRService) GetLeaveRequest(db *gorm.DB, id uuid.UUID) (*models.LeaveRequest, error) {
	var req models.LeaveRequest
	if err := db.Preload("Staff").Preload("ApprovedBy").Preload("SupportingDoc").
		First(&req, id).Error; err != nil {
		return nil, err
	}
	return &req, nil
}

// ListLeaveRequests returns leave requests, scoped by actor when not HR/admin
func (s *HRService) ListLeaveRequests(db *gorm.DB, filters map[string]interface{}) ([]models.LeaveRequest, error) {
	var reqs []models.LeaveRequest
	query := db.Preload("Staff").Preload("ApprovedBy")

	if staffID, ok := filters["staff_id"]; ok && staffID != "" {
		query = query.Where("staff_id = ?", staffID)
	}
	if status, ok := filters["status"]; ok && status != "" {
		query = query.Where("status = ?", status)
	}
	if leaveType, ok := filters["leave_type"]; ok && leaveType != "" {
		query = query.Where("leave_type = ?", leaveType)
	}

	if err := query.Order("created_at desc").Find(&reqs).Error; err != nil {
		return nil, err
	}
	return reqs, nil
}

// ApproveLeaveRequest marks a leave request as approved
func (s *HRService) ApproveLeaveRequest(db *gorm.DB, id uuid.UUID, approverID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var req models.LeaveRequest
		if err := tx.First(&req, id).Error; err != nil {
			return err
		}
		if req.Status != models.LeaveStatusPending {
			return errors.New("only pending leave requests can be approved")
		}
		now := time.Now()
		return tx.Model(&req).Updates(map[string]interface{}{
			"status":            models.LeaveStatusApproved,
			"approved_by_id":    approverID,
			"approved_at":       now,
			"approver_comments": comments,
		}).Error
	})
}

// RejectLeaveRequest marks a leave request as rejected
func (s *HRService) RejectLeaveRequest(db *gorm.DB, id uuid.UUID, approverID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var req models.LeaveRequest
		if err := tx.First(&req, id).Error; err != nil {
			return err
		}
		if req.Status != models.LeaveStatusPending {
			return errors.New("only pending leave requests can be rejected")
		}
		now := time.Now()
		return tx.Model(&req).Updates(map[string]interface{}{
			"status":            models.LeaveStatusRejected,
			"approved_by_id":    approverID,
			"approved_at":       now,
			"approver_comments": comments,
		}).Error
	})
}

// CancelLeaveRequest allows the requesting staff member to cancel their own request
func (s *HRService) CancelLeaveRequest(db *gorm.DB, id uuid.UUID, staffID uuid.UUID) error {
	var req models.LeaveRequest
	if err := db.First(&req, id).Error; err != nil {
		return err
	}
	if req.StaffID != staffID {
		return errors.New("you can only cancel your own leave requests")
	}
	if req.Status != models.LeaveStatusPending {
		return errors.New("only pending leave requests can be cancelled")
	}
	return db.Model(&req).Update("status", models.LeaveStatusCancelled).Error
}

// ─── HR Analytics ────────────────────────────────────────────────────────────

// GetAnalytics computes HR analytics from live DB data
func (s *HRService) GetAnalytics(db *gorm.DB) (*models.HRAnalytics, error) {
	analytics := &models.HRAnalytics{
		StaffByDepartment:    []models.DeptHeadcount{},
		StaffByEmploymentType: []models.EmploymentTypeSplit{},
		LeaveByStatus:        []models.LeaveStatusCount{},
		LeaveByType:          []models.LeaveTypeCount{},
	}

	// Total and active staff (from users, not staff_profiles, since not all staff may have profiles yet)
	db.Model(&models.User{}).Where("account_type = ?", models.AccountTypeStaff).Count(&analytics.TotalStaff)
	db.Model(&models.User{}).Where("account_type = ? AND is_active = true", models.AccountTypeStaff).Count(&analytics.ActiveStaff)

	// Headcount by department
	var deptCounts []models.DeptHeadcount
	db.Raw(`
		SELECT d.id AS department_id, d.name AS department_name, COUNT(u.id) AS count
		FROM users u
		JOIN departments d ON d.id = u.department_id
		WHERE u.account_type = 'staff' AND u.deleted_at IS NULL
		GROUP BY d.id, d.name
		ORDER BY count DESC
	`).Scan(&deptCounts)
	analytics.StaffByDepartment = deptCounts

	// Employment type split from staff_profiles
	var empTypes []models.EmploymentTypeSplit
	db.Raw(`
		SELECT employment_type, COUNT(*) AS count
		FROM staff_profiles
		WHERE deleted_at IS NULL
		GROUP BY employment_type
	`).Scan(&empTypes)
	analytics.StaffByEmploymentType = empTypes

	// Leave requests by status
	var leaveStatuses []models.LeaveStatusCount
	db.Raw(`
		SELECT status, COUNT(*) AS count
		FROM leave_requests
		WHERE deleted_at IS NULL
		GROUP BY status
	`).Scan(&leaveStatuses)
	analytics.LeaveByStatus = leaveStatuses

	// Leave requests by type
	var leaveTypes []models.LeaveTypeCount
	db.Raw(`
		SELECT leave_type, COUNT(*) AS count
		FROM leave_requests
		WHERE deleted_at IS NULL
		GROUP BY leave_type
	`).Scan(&leaveTypes)
	analytics.LeaveByType = leaveTypes

	// Contracts expiring in 30 / 60 / 90 days
	now := time.Now()
	db.Model(&models.StaffProfile{}).
		Where("contract_end_date IS NOT NULL AND contract_end_date BETWEEN ? AND ?", now, now.AddDate(0, 0, 30)).
		Count(&analytics.ContractsExpiringIn30)
	db.Model(&models.StaffProfile{}).
		Where("contract_end_date IS NOT NULL AND contract_end_date BETWEEN ? AND ?", now, now.AddDate(0, 0, 60)).
		Count(&analytics.ContractsExpiringIn60)
	db.Model(&models.StaffProfile{}).
		Where("contract_end_date IS NOT NULL AND contract_end_date BETWEEN ? AND ?", now, now.AddDate(0, 0, 90)).
		Count(&analytics.ContractsExpiringIn90)

	return analytics, nil
}

// ─── Staff Applications ───────────────────────────────────────────────────────

// SubmitApplication records a public self-onboarding application.
// No authentication required — called from the public portal.
func (s *HRService) SubmitApplication(db *gorm.DB, app *models.StaffApplication) error {
	if app.Email == "" {
		return errors.New("email is required")
	}
	if app.FirstName == "" || app.LastName == "" {
		return errors.New("first_name and last_name are required")
	}

	// Prevent duplicate pending applications for the same email
	var existing models.StaffApplication
	if err := db.Where("email = ? AND status = ?", app.Email, models.ApplicationStatusPending).
		First(&existing).Error; err == nil {
		return errors.New("a pending application already exists for this email address")
	}

	app.Status = models.ApplicationStatusPending
	return db.Create(app).Error
}

// ListApplications returns applications with optional status filter
func (s *HRService) ListApplications(db *gorm.DB, status string) ([]models.StaffApplication, error) {
	var apps []models.StaffApplication
	query := db.Preload("Department").Preload("ReviewedBy")
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.Order("created_at desc").Find(&apps).Error; err != nil {
		return nil, err
	}
	return apps, nil
}

// GetApplication retrieves a single application by ID
func (s *HRService) GetApplication(db *gorm.DB, id uuid.UUID) (*models.StaffApplication, error) {
	var app models.StaffApplication
	if err := db.Preload("Department").Preload("ReviewedBy").First(&app, id).Error; err != nil {
		return nil, err
	}
	return &app, nil
}

// ApproveApplicationResult carries the outcome of an approval so the handler
// can return the temp password ONCE to the HR officer.
type ApproveApplicationResult struct {
	User         *models.User         `json:"user"`
	StaffProfile *models.StaffProfile `json:"staff_profile"`
	TempPassword string               `json:"temp_password"`
}

// ApproveApplication atomically:
//  1. Creates a User account with the supplied temp password
//  2. Links or creates a StaffProfile
//  3. Marks the application as approved
func (s *HRService) ApproveApplication(
	db *gorm.DB,
	appID uuid.UUID,
	reviewerID uuid.UUID,
	tempPassword string,
	roleID uuid.UUID,
	reviewerNotes string,
) (*ApproveApplicationResult, error) {
	if tempPassword == "" {
		return nil, errors.New("temp_password is required for approval")
	}

	var result ApproveApplicationResult

	err := db.Transaction(func(tx *gorm.DB) error {
		// 1. Load the application
		var app models.StaffApplication
		if err := tx.First(&app, appID).Error; err != nil {
			return err
		}
		if app.Status != models.ApplicationStatusPending {
			return errors.New("only pending applications can be approved")
		}

		// 2. Ensure no user already exists with this email
		var userCount int64
		tx.Model(&models.User{}).Where("email = ?", app.Email).Count(&userCount)
		if userCount > 0 {
			return errors.New("a user account already exists for this email address")
		}

		// 3. Hash temp password
		hashed, err := bcrypt.GenerateFromPassword([]byte(tempPassword), bcrypt.DefaultCost)
		if err != nil {
			return err
		}

		// 4. Generate unique referral code
		var referralCode string
		for {
			referralCode = utils.GenerateReferralCode()
			var exists int64
			tx.Model(&models.User{}).Where("my_referral_code = ?", referralCode).Count(&exists)
			if exists == 0 {
				break
			}
		}

		// 5. Create User
		user := &models.User{
			Email:         app.Email,
			PasswordHash:  string(hashed),
			AccountType:   models.AccountTypeStaff,
			FirstName:     app.FirstName,
			LastName:      app.LastName,
			ContactNumber: app.ContactNumber,
			Position:      app.Position,
			DepartmentID:  app.DepartmentID,
			RoleID:        roleID,
			IsActive:      true,
			IsVerified:    true,
			MyReferralCode: referralCode,
			AssignedRegions: "[]",
		}
		if err := tx.Create(user).Error; err != nil {
			return err
		}

		// 6. Link existing offline profile or create a new StaffProfile
		var profile models.StaffProfile
		existingProfile := tx.Where("email = ? AND user_id IS NULL", app.Email).First(&profile)

		if existingProfile.Error == nil {
			// Link the existing offline profile to the new user
			now := time.Now()
			if err := tx.Model(&profile).Updates(map[string]interface{}{
				"user_id":        user.ID,
				"profile_status": models.ProfileStatusActive,
				"full_name":      app.FirstName + " " + app.LastName,
				"is_onboarded":   true,
				"onboarded_at":   now,
			}).Error; err != nil {
				return err
			}
		} else {
			// Create a fresh StaffProfile from application data
			profile = models.StaffProfile{
				UserID:           &user.ID,
				FullName:         app.FirstName + " " + app.LastName,
				Email:            app.Email,
				ContactNumber:    app.ContactNumber,
				ProfileStatus:    models.ProfileStatusActive,
				NationalID:       app.NationalID,
				Gender:           app.Gender,
				DateOfBirth:      app.DateOfBirth,
				EmploymentType:   app.EmploymentType,
				EmploymentNumber: app.EmploymentNumber,
				SalaryScale:      app.SalaryScale,
				Qualifications:   app.Qualifications,
				IsOnboarded:      true,
			}
			now := time.Now()
			profile.OnboardedAt = &now
			if err := tx.Create(&profile).Error; err != nil {
				return err
			}
		}

		// 7. Mark application as approved
		now := time.Now()
		regionsJSON, _ := json.Marshal([]string{})
		_ = regionsJSON
		if err := tx.Model(&app).Updates(map[string]interface{}{
			"status":         models.ApplicationStatusApproved,
			"reviewed_by_id": reviewerID,
			"reviewed_at":    now,
			"reviewer_notes": reviewerNotes,
		}).Error; err != nil {
			return err
		}

		result.User = user
		result.StaffProfile = &profile
		result.TempPassword = tempPassword
		return nil
	})

	if err != nil {
		return nil, err
	}
	// Scrub password hash before returning
	result.User.PasswordHash = ""
	return &result, nil
}

// RejectApplication marks an application as rejected with reviewer notes
func (s *HRService) RejectApplication(
	db *gorm.DB,
	appID uuid.UUID,
	reviewerID uuid.UUID,
	reviewerNotes string,
) error {
	var app models.StaffApplication
	if err := db.First(&app, appID).Error; err != nil {
		return err
	}
	if app.Status != models.ApplicationStatusPending {
		return errors.New("only pending applications can be rejected")
	}
	now := time.Now()
	return db.Model(&app).Updates(map[string]interface{}{
		"status":         models.ApplicationStatusRejected,
		"reviewed_by_id": reviewerID,
		"reviewed_at":    now,
		"reviewer_notes": reviewerNotes,
	}).Error
}
