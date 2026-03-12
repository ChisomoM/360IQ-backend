package services

import (
	"backend/models"
	"backend/utils"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type ApplicationService struct {
	emailService    *EmailService
	approvalService *ApprovalService
}

func NewApplicationService(emailService *EmailService, approvalService *ApprovalService) *ApplicationService {
	return &ApplicationService{
		emailService:    emailService,
		approvalService: approvalService,
	}
}

func (s *ApplicationService) CreateApplication(db *gorm.DB, req models.JoinApplication) (*models.JoinApplication, error) {
	// 1. Check if application already exists (Email)
	var count int64
	db.Model(&models.JoinApplication{}).Where("email = ?", req.Email).Count(&count)
	if count > 0 {
		return nil, errors.New("an application with this email already exists")
	}

	// 2. Check if user already exists in permanent records
	var userCount int64
	db.Model(&models.User{}).Where("email = ?", req.Email).Count(&userCount)
	if userCount > 0 {
		return nil, errors.New("a user with this email already exists")
	}

	// 3. Set Default Password (since it's removed from form)
	hashedPassword, _ := bcrypt.GenerateFromPassword([]byte("ChangeMe123!"), bcrypt.DefaultCost)
	req.PasswordHash = string(hashedPassword)

	req.Status = "pending"
	req.ApplicationDate = time.Now()

	if err := db.Create(&req).Error; err != nil {
		return nil, fmt.Errorf("failed to create application: %w", err)
	}

	// 4. Send Welcome Email
	go func() {
		subject := "Welcome to University of Lusaka!"
		body := fmt.Sprintf("Hello %s,\n\nYour application to University of Lusaka has been received. You will be notified once verified.\n\nRegards,\nAdmissions Team", req.FirstName)
		s.emailService.SendEmail(req.Email, subject, body)
	}()

	return &req, nil
}

func (s *ApplicationService) ListApplications(db *gorm.DB, status string, actor *models.User) ([]models.JoinApplication, error) {
	var apps []models.JoinApplication
	query := db.Model(&models.JoinApplication{})

	if actor != nil {
		query = ApplyRegionalFilter(query, actor)
	}

	if status != "" {
		if status == "rejected" {
			query = query.Unscoped().Where("deleted_at IS NOT NULL")
		} else {
			query = query.Where("status = ?", status)
		}
	}

	if err := query.Order("created_at desc").Find(&apps).Error; err != nil {
		return nil, err
	}
	return apps, nil
}

func (s *ApplicationService) GetApplicationByID(db *gorm.DB, id uuid.UUID) (*models.JoinApplication, error) {
	var app models.JoinApplication
	if err := db.Unscoped().First(&app, id).Error; err != nil {
		return nil, err
	}
	return &app, nil
}

func (s *ApplicationService) ApproveApplication(db *gorm.DB, id uuid.UUID) (*models.User, error) {
	var app models.JoinApplication
	if err := db.First(&app, id).Error; err != nil {
		return nil, fmt.Errorf("application not found: %w", err)
	}

	if app.Status == "approved" {
		return nil, errors.New("application already approved")
	}

	// 1. Assign Role (Teacher)
	var teacherRole models.Role
	if err := db.Where("name ILIKE ?", "teacher").First(&teacherRole).Error; err != nil {
		return nil, errors.New("default role 'teacher' not found")
	}

	// 2. Generate Referral Code for the new user
	var myReferralCode string
	for {
		myReferralCode = utils.GenerateReferralCode()
		var exists int64
		db.Model(&models.User{}).Where("my_referral_code = ?", myReferralCode).Count(&exists)
		if exists == 0 {
			break
		}
	}

	// 3. Create User
	user := models.User{
		Email:           app.Email,
		PasswordHash:    app.PasswordHash,
		FirstName:       app.FirstName,
		LastName:        app.LastName,
		RoleID:          teacherRole.ID,
		IsActive:        true,
		IsVerified:      true,
		AssignedRegions: "[]", // Initialize with empty JSON array

		NRC:           app.NRC,
		ContactNumber: app.ContactNumber,
		Gender:        app.Gender,
		DateOfBirth:   app.DateOfBirth,
		School:        app.School,
		District:      app.District,
		Province:      app.Province,
		POBox:         app.POBox,

		TSManNo:          app.TSManNo,
		EmploymentNo:     app.EmploymentNo,
		SalaryScale:      app.SalaryScale,
		PreviousUnion:    app.PreviousUnion,
		PayPoint:         app.PayPoint,
		PayPointDistrict: app.PayPointDistrict,

		ReasonForJoining: app.ReasonForJoining,
		ApplicationDate:  app.ApplicationDate,
		MyReferralCode:   myReferralCode,

		NRCFront:           app.NRCFront,
		NRCBack:            app.NRCBack,
		ApplicantSignature: app.ApplicantSignature,
	}

	if err := db.Create(&user).Error; err != nil {
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	// 4. Update Application Status
	app.Status = "approved"
	db.Save(&app)

	// 5. Handle Referral if applicable
	if app.ReferralCode != "" {
		var referrer models.User
		if err := db.Where("my_referral_code = ?", app.ReferralCode).First(&referrer).Error; err == nil {
			referral := models.Referral{
				ReferrerID:    referrer.ID,
				ReferredEmail: user.Email,
				Status:        "pending",
			}
			db.Create(&referral)
		}
	}

	// 6. Send Approval Email
	go func() {
		subject := "Application Approved - University of Lusaka"
		body := fmt.Sprintf("Hello %s,\n\nYour application to University of Lusaka has been approved!\n\nYou can now log in using the following credentials:\n\nEmail: %s\nDefault Password: ChangeMe123!\n\nNote: Please change your password after your first login for security.\n\nRegards,\nAdmissions Team", user.FirstName, user.Email)
		s.emailService.SendEmail(user.Email, subject, body)
	}()

	return &user, nil
}

func (s *ApplicationService) RejectApplication(db *gorm.DB, id uuid.UUID) error {
	var app models.JoinApplication
	if err := db.First(&app, id).Error; err != nil {
		return err
	}

	app.Status = "rejected"
	db.Save(&app)

	// Soft delete
	return db.Delete(&app).Error
}
