package services

import (
	"backend/models"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type StudentService struct {
	emailService *EmailService
}

func NewStudentService(emailService *EmailService) *StudentService {
	return &StudentService{
		emailService: emailService,
	}
}

// CreateApplication submits a new student application and creates a user account
func (s *StudentService) CreateApplication(db *gorm.DB, req *models.Application, password string) (*models.Application, error) {
	return s.createApplicationWithTransaction(db, req, password)
}

func (s *StudentService) createApplicationWithTransaction(db *gorm.DB, req *models.Application, password string) (*models.Application, error) {
	// Start transaction
	tx := db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}

	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 1. Check for existing email
	var count int64
	tx.Model(&models.User{}).Where("email = ?", req.Email).Count(&count)
	if count > 0 {
		tx.Rollback()
		return nil, errors.New("a user with this email already exists")
	}

	// 2. Create User Account
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		tx.Rollback()
		return nil, err
	}

	user := models.User{
		Email:           req.Email,
		PasswordHash:    string(hashedPassword),
		FirstName:       req.FirstName,
		LastName:        req.LastName,
		AccountType:     models.AccountTypeStudent,
		IsActive:        true,
		IsVerified:      false, // Pending approval
		AssignedRegions: "[]",
		// Copy relevant fields
		ContactNumber: req.PhoneNumber,
		NRC:           req.NRC,
		Gender:        req.Gender,
		DateOfBirth:   req.DateOfBirth,
	}

	if err := tx.Create(&user).Error; err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	// 3. Create Application linked to User
	req.UserID = user.ID
	req.Status = "pending"
	req.ApplicationDate = time.Now()

	if err := tx.Create(req).Error; err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("failed to create application: %w", err)
	}

	// Commit transaction
	if err := tx.Commit().Error; err != nil {
		return nil, err
	}

	// 4. Send Confirmation Email
	go func() {
		subject := "Application Received - University of Lusaka"
		body := fmt.Sprintf("Hello %s,\n\nYour application to %s has been received.\n\nYou can log in to track your status.\n\nRegards,\nAdmissions Team", req.FirstName, req.ProgrammeOfStudy)
		s.emailService.SendEmail(req.Email, subject, body)
	}()

	return req, nil
}

// ListApplications retrieves applications with optional filtering
func (s *StudentService) ListApplications(db *gorm.DB, status string, programme string) ([]models.Application, error) {
	var apps []models.Application
	query := db.Model(&models.Application{}).Preload("User").Preload("Department")

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if programme != "" {
		query = query.Where("programme_of_study ILIKE ?", "%"+programme+"%")
	}

	if err := query.Order("created_at desc").Find(&apps).Error; err != nil {
		return nil, err
	}
	return apps, nil
}

// GetApplication retrieves a single application
func (s *StudentService) GetApplication(db *gorm.DB, id uuid.UUID) (*models.Application, error) {
	var app models.Application
	if err := db.Preload("User").Preload("Department").First(&app, id).Error; err != nil {
		return nil, err
	}
	return &app, nil
}

// GetApplicationByUserID retrieves an application by user ID
func (s *StudentService) GetApplicationByUserID(db *gorm.DB, userID uuid.UUID) (*models.Application, error) {
	var app models.Application
	if err := db.Preload("User").Preload("Department").Where("user_id = ?", userID).First(&app).Error; err != nil {
		return nil, err
	}
	return &app, nil
}

// UpdateApplicationStatus updates status and comments
func (s *StudentService) UpdateApplicationStatus(db *gorm.DB, id uuid.UUID, status string, comment string, reviewerID uuid.UUID) (*models.Application, error) {
	var app models.Application
	if err := db.First(&app, id).Error; err != nil {
		return nil, err
	}

	app.Status = status
	app.ReviewComments = comment
	app.ReviewedBy = &reviewerID
	now := time.Now()
	app.ReviewedAt = &now

	if err := db.Save(&app).Error; err != nil {
		return nil, err
	}

	// Notify user via email
	go func() {
		s.emailService.SendEmail(app.Email, "Application Status Update", fmt.Sprintf("Your application status has been updated to: %s", status))
	}()

	return &app, nil
}

// ApproveApplication approves an application and creates a Student record
func (s *StudentService) ApproveApplication(db *gorm.DB, id uuid.UUID, approvedBy uuid.UUID) (*models.Student, error) {
	tx := db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	defer tx.Rollback()

	var app models.Application
	if err := tx.First(&app, id).Error; err != nil {
		return nil, err
	}

	if app.Status == "approved" {
		return nil, errors.New("application already approved")
	}

	// 1. Update Application Status
	now := time.Now()
	app.Status = "approved"
	app.ReviewedBy = &approvedBy
	app.ReviewedAt = &now
	if err := tx.Save(&app).Error; err != nil {
		return nil, err
	}

	// 2. Generate Student ID
	// Format: UOL-{YEAR}-{PROG_PREFIX}-{SEQ}
	year := time.Now().Year()
	progPrefix := "ST" // Default or derive from Programme
	if len(app.ProgrammeOfStudy) >= 2 {
		progPrefix = app.ProgrammeOfStudy[:2]
	}

	// Get sequence
	var count int64
	tx.Model(&models.Student{}).Count(&count)
	studentID := fmt.Sprintf("UOL-%d-%s-%05d", year, progPrefix, count+1)

	// 3. Create Student Record
	student := models.Student{
		UserID:           app.UserID,
		ApplicationID:    &app.ID,
		StudentID:        studentID,
		EnrollmentStatus: "active",
		CurrentYear:      app.YearOfStudy,
		CurrentSemester:  1,
		EnrollmentDate:   time.Now(),
	}

	if err := tx.Create(&student).Error; err != nil {
		return nil, fmt.Errorf("failed to create student record: %w", err)
	}

	// 4. Update User Profile
	if err := tx.Model(&models.User{}).Where("id = ?", app.UserID).Updates(map[string]interface{}{
		"is_verified": true,
		// Assign Student Role if using RBAC roles in addition to AccountType
	}).Error; err != nil {
		return nil, err
	}

	if err := tx.Commit().Error; err != nil {
		return nil, err
	}

	// 5. Send Notification
	go func() {
		s.emailService.SendEmail(app.Email, "Application Approved", fmt.Sprintf("Congratulations! You have been enrolled. Your Student ID is %s.", studentID))
	}()

	return &student, nil
}

// ListStudents retrieves enrolled students
func (s *StudentService) ListStudents(db *gorm.DB, prog string) ([]models.Student, error) {
	var students []models.Student
	query := db.Model(&models.Student{}).Preload("User").Preload("Application")

	if prog != "" {
		// Join with application for filtering by programme
		query = query.Joins("JOIN applications ON applications.id = students.application_id").
			Where("applications.programme_of_study ILIKE ?", "%"+prog+"%")
	}

	if err := query.Find(&students).Error; err != nil {
		return nil, err
	}
	return students, nil
}

// GetStudent retrieves a student profile
func (s *StudentService) GetStudent(db *gorm.DB, id uuid.UUID) (*models.Student, error) {
	var student models.Student
	if err := db.Preload("User").Preload("Application").First(&student, id).Error; err != nil {
		return nil, err
	}
	return &student, nil
}
