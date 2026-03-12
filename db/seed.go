package db

import (
	"backend/models"
	config "backend/pkg"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Seed populates the database with initial data
func Seed(cfg *config.Config, logger *zap.SugaredLogger) error {
	logger.Info("Seeding databases...")

	// Seed meta DB
	metaDB := GetMetaDB()
	if err := seedMetaDB(metaDB, cfg, logger); err != nil {
		return err
	}

	// Seed tenant DBs
	for name, tenantDB := range instance.tenantDBs {
		if err := SeedTenantDB(tenantDB, name, cfg, logger); err != nil {
			return err
		}
	}

	logger.Info("Seeding completed successfully")
	return nil
}

// seedMetaDB seeds the meta database
func seedMetaDB(db *gorm.DB, cfg *config.Config, logger *zap.SugaredLogger) error {
	var count int64
	db.Model(&models.Tenant{}).Count(&count)
	if count > 0 {
		logger.Info("Meta DB already seeded, skipping.")
		return nil
	}

	// Example: Seed initial tenant
	namePrefix := strings.ToUpper(strings.Split(cfg.DefaultTenantID, "-")[0])
	var tenant models.Tenant
	err := db.Where("name = ?", namePrefix).First(&tenant).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			tenant = models.Tenant{
				Name:     namePrefix,
				DBName:   cfg.DefaultTenantID,
				Status:   "active",
				Config:   "{}",
				Features: "{}",
			}
			if err := db.Create(&tenant).Error; err != nil {
				logger.Errorf("Failed to seed tenant: %v", err)
				return err
			}
		} else {
			return err
		}
	}
	logger.Info("Seeded meta DB")
	return nil
}

// SeedTenantDB seeds a tenant database (Exported)
func SeedTenantDB(db *gorm.DB, name string, cfg *config.Config, logger *zap.SugaredLogger) error {
	// Define all permissions with categories
	permissions := []models.Permission{
		// Member Management
		{Code: "view_all_members", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can view all member records across the union"},
		{Code: "view_region_members", Category: "MEMBERS", Description: "Can view members in assigned regions"},
		{Code: "approve_members_batch", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can approve bulk member applications"},
		{Code: "approve_members_single", Category: "MEMBERS", Description: "Can approve individual member applications"},
		{Code: "delete_member", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can delete member records"},
		{Code: "edit_member", Category: "MEMBERS", Description: "Can edit member details"},

		// Join Applications
		{Code: "view_applications", Category: "MEMBERS", Description: "Can view membership applications"},
		{Code: "manage_applications", Category: "MEMBERS", Description: "Can approve or reject applications"},

		// Partnerships
		{Code: "view_partnerships", Category: "PARTNERSHIPS", Description: "Can view all partnerships"},
		{Code: "manage_partnerships", Category: "PARTNERSHIPS", IsGlobalOnly: true, Description: "Can create/edit/delete partnerships"},

		// Financial
		{Code: "view_all_financials", Category: "FINANCE", IsGlobalOnly: true, Description: "Can view all union financial reports"},
		{Code: "view_region_financials", Category: "FINANCE", Description: "Can view financial data for assigned regions"},
		{Code: "process_payment_small", Category: "FINANCE", Description: "Can process payments under K3000"},
		{Code: "process_payment_large", Category: "FINANCE", IsGlobalOnly: true, Description: "Can process payments over K3000"},
		{Code: "approve_payouts", Category: "FINANCE", IsGlobalOnly: true, Description: "Can approve affiliate and reward payouts"},

		// System & Support
		{Code: "manage_users", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can manage internal administrative users"},
		{Code: "view_audit_logs", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can view system-wide audit logs"},
		{Code: "system_settings", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can modify global system configuration"},
		{Code: "view_approvals", Category: "SYSTEM", Description: "Can view the approval request queue"},
		{Code: "send_sms_all", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can send SMS to all members"},
		{Code: "send_sms_region", Category: "SYSTEM", Description: "Can send SMS to region members"},

		// UNIDIS DMS Permissions
		{Code: "manage_departments", Category: "DMS", IsGlobalOnly: true, Description: "Can create/edit/delete departments"},
		{Code: "view_departments", Category: "DMS", Description: "Can view department details"},
		{Code: "upload_documents", Category: "DMS", Description: "Can upload new documents"},
		{Code: "view_documents", Category: "DMS", Description: "Can view and download documents"},
		{Code: "manage_documents", Category: "DMS", Description: "Can manage document versions and metadata"},
		{Code: "approve_documents", Category: "DMS", IsGlobalOnly: true, Description: "Can approve or reject document workflows"},

		// Student Management
		{Code: "view_students", Category: "STUDENTS", Description: "Can view student records"},
		{Code: "manage_students", Category: "STUDENTS", Description: "Can edit student records"},
		{Code: "approve_applications", Category: "STUDENTS", Description: "Can approve student applications"},

		// Payment Management (Extended)
		{Code: "view_payments", Category: "FINANCE", Description: "Can view payment records"},
		{Code: "manage_payments", Category: "FINANCE", Description: "Can verify/reject payments"},

		// Analytics Permissions
		{Code: "view_enrollment_analytics", Category: "ANALYTICS", Description: "View enrollment trend reports"},
		{Code: "view_application_analytics", Category: "ANALYTICS", Description: "View application analytics and funnels"},
		{Code: "view_program_analytics", Category: "ANALYTICS", Description: "View program performance metrics"},
		{Code: "export_analytics_data", Category: "ANALYTICS", Description: "Export analytics data to CSV"},
	}

	// Seed all permissions
	var seededPermissions []models.Permission
	for _, p := range permissions {
		var perm models.Permission
		// Find existing or create/update
		if err := db.Where("code = ?", p.Code).First(&perm).Error; err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&p).Error; err != nil {
					logger.Errorf("Failed to seed permission %s: %v", p.Code, err)
					return err
				}
				perm = p
			} else {
				return err
			}
		} else {
			// Update existing permission fields
			db.Model(&perm).Updates(map[string]interface{}{
				"category":       p.Category,
				"is_global_only": p.IsGlobalOnly,
				"description":    p.Description,
			})
		}
		seededPermissions = append(seededPermissions, perm)
	}

	// Define Roles with Levels
	roles := []models.Role{
		{Name: "super_admin", Level: "global", Description: "System Administrator with full access"},
		{Name: "president", Level: "global", Description: "Union President"},
		{Name: "vice_president", Level: "global", Description: "Union Vice President"},
		{Name: "regional_admin", Level: "provincial", Description: "Provincial Administrator"},
		{Name: "district_admin", Level: "district", Description: "District Administrator"}, // New role
		{Name: "operations", Level: "global", Description: "Operations Team"},
		{Name: "finance", Level: "global", Description: "Finance Team"},
		{Name: "support", Level: "global", Description: "Support Team"},
		{Name: "teacher", Level: "district", IsDefault: true, Description: "Standard Member"},
		{Name: "student", Level: "district", Description: "Student User"}, // Added student role
	}

	roleMap := make(map[string]models.Role)
	for _, r := range roles {
		var role models.Role
		err := db.Where("name = ?", r.Name).First(&role).Error
		if err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&r).Error; err != nil {
					logger.Errorf("Failed to seed role %s: %v", r.Name, err)
					return err
				}
				role = r
			} else {
				return err
			}
		}
		roleMap[role.Name] = role
	}

	// Update Super Admin Permissions
	superAdminRole := roleMap["super_admin"]
	db.Model(&superAdminRole).Association("Permissions").Replace(seededPermissions)

	// Create default admin user
	var user models.User
	err := db.Where("email = ?", "admin@unidis.com").First(&user).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			user = models.User{
				Email:           "admin@unidis.com",
				PasswordHash:    "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
				RoleID:          superAdminRole.ID,
				IsActive:        true,
				IsVerified:      true,
				FirstName:       "System",
				LastName:        "Admin",
				AssignedRegions: "[]",
			}
			if err := db.Create(&user).Error; err != nil {
				logger.Errorf("Failed to seed user: %v", err)
				return err
			}
		} else {
			return err
		}
	}

	// Ensure existing admin user has the correct role and is active/verified
	db.Model(&user).Updates(map[string]interface{}{
		"role_id":       superAdminRole.ID,
		"is_active":     true,
		"is_verified":   true,
		"password_hash": "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
	})
	// Seed Admissions Department
	var admissionsDept models.Department
	err = db.Where("name = ?", "Admissions").First(&admissionsDept).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			admissionsDept = models.Department{
				Name:        "Admissions",
				Description: "Handles student applications and enrollment",
				Code:        "ADM",
			}
			if err := db.Create(&admissionsDept).Error; err != nil {
				logger.Errorf("Failed to seed department: %v", err)
			}
		}
	}

	// Seed Document Categories
	if admissionsDept.ID != uuid.Nil {
		docCategories := []models.DocumentCategory{
			{Name: "Academic Records", Description: "Transcripts, Certificates", DepartmentID: &admissionsDept.ID},
			{Name: "Identification", Description: "NRC, Passport, Photos", DepartmentID: &admissionsDept.ID},
			{Name: "Payment Receipts", Description: "Proof of Payment", DepartmentID: &admissionsDept.ID},
		}

		for _, dc := range docCategories {
			var existing models.DocumentCategory
			if err := db.Where("name = ?", dc.Name).First(&existing).Error; err != nil {
				if gorm.ErrRecordNotFound == err {
					if err := db.Create(&dc).Error; err != nil {
						logger.Errorf("Failed to seed doc category: %v", err)
					}
				}
			}
		}
	}

	// Seed Student Dummy Data
	if err := seedStudentData(db, logger); err != nil {
		logger.Errorf("Failed to seed student data: %v", err)
	}

	// Seed Document Dummy Data
	if err := seedDocumentData(db, logger); err != nil {
		logger.Errorf("Failed to seed document data: %v", err)
	}

	logger.Infof("Seeded tenant DB: %s", name)
	return nil
}

// seedStudentData creates dummy student applications and enrolled students
func seedStudentData(db *gorm.DB, logger *zap.SugaredLogger) error {
	// Check if data already exists
	var studentCount int64
	db.Model(&models.Student{}).Count(&studentCount)
	if studentCount > 0 {
		logger.Info("Student data already seeded, skipping.")
		return nil
	}

	// Get student role
	var studentRole models.Role
	if err := db.Where("name = ?", "student").First(&studentRole).Error; err != nil {
		logger.Errorf("Student role not found: %v", err)
		return err
	}

	// Create Academic Departments
	departments := []models.Department{
		{Name: "Computer Science", Code: "CS", Description: "Department of Computer Science and Information Technology", IsActive: true},
		{Name: "Business Administration", Code: "BA", Description: "School of Business and Management", IsActive: true},
		{Name: "Engineering", Code: "ENG", Description: "Faculty of Engineering", IsActive: true},
		{Name: "Education", Code: "EDU", Description: "School of Education", IsActive: true},
		{Name: "Law", Code: "LAW", Description: "School of Law", IsActive: true},
		{Name: "Medicine", Code: "MED", Description: "School of Medicine and Health Sciences", IsActive: true},
	}

	deptMap := make(map[string]models.Department)
	for _, dept := range departments {
		var existing models.Department
		if err := db.Where("code = ?", dept.Code).First(&existing).Error; err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&dept).Error; err != nil {
					return err
				}
				deptMap[dept.Code] = dept
			} else {
				return err
			}
		} else {
			deptMap[dept.Code] = existing
		}
	}

	// Define student dummy data
	type StudentData struct {
		FirstName         string
		LastName          string
		Email             string
		PhoneNumber       string
		Gender            string
		NRC               string
		ProgrammeOfStudy  string
		DepartmentCode    string
		ModeOfStudy       string
		Intake            string
		YearOfStudy       int
		Status            string // Application status
		EnrollmentStatus  string // For enrolled students only
		CurrentYear       int    // For enrolled students
		CurrentSemester   int
		GPA               float64
		ShouldEnroll      bool
	}

	studentsData := []StudentData{
		// Enrolled Students - Active
		{
			FirstName: "John", LastName: "Mwansa", Email: "john.mwansa@student.unidis.com",
			PhoneNumber: "+260977123456", Gender: "Male", NRC: "123456/78/1",
			ProgrammeOfStudy: "BSc Computer Science", DepartmentCode: "CS",
			ModeOfStudy: "Full-time", Intake: "January 2024", YearOfStudy: 2,
			Status: "enrolled", EnrollmentStatus: "active", CurrentYear: 2, CurrentSemester: 1, GPA: 3.8,
			ShouldEnroll: true,
		},
		{
			FirstName: "Grace", LastName: "Phiri", Email: "grace.phiri@student.unidis.com",
			PhoneNumber: "+260966234567", Gender: "Female", NRC: "234567/89/1",
			ProgrammeOfStudy: "MBA Business Administration", DepartmentCode: "BA",
			ModeOfStudy: "Part-time", Intake: "September 2023", YearOfStudy: 3,
			Status: "enrolled", EnrollmentStatus: "active", CurrentYear: 3, CurrentSemester: 2, GPA: 3.6,
			ShouldEnroll: true,
		},
		{
			FirstName: "Peter", LastName: "Banda", Email: "peter.banda@student.unidis.com",
			PhoneNumber: "+260955345678", Gender: "Male", NRC: "345678/90/1",
			ProgrammeOfStudy: "BEng Civil Engineering", DepartmentCode: "ENG",
			ModeOfStudy: "Full-time", Intake: "January 2022", YearOfStudy: 4,
			Status: "enrolled", EnrollmentStatus: "active", CurrentYear: 4, CurrentSemester: 1, GPA: 3.9,
			ShouldEnroll: true,
		},
		{
			FirstName: "Mary", LastName: "Zulu", Email: "mary.zulu@student.unidis.com",
			PhoneNumber: "+260944456789", Gender: "Female", NRC: "456789/01/1",
			ProgrammeOfStudy: "Bachelor of Education", DepartmentCode: "EDU",
			ModeOfStudy: "Full-time", Intake: "January 2023", YearOfStudy: 3,
			Status: "enrolled", EnrollmentStatus: "active", CurrentYear: 3, CurrentSemester: 1, GPA: 3.7,
			ShouldEnroll: true,
		},
		{
			FirstName: "James", LastName: "Tembo", Email: "james.tembo@student.unidis.com",
			PhoneNumber: "+260933567890", Gender: "Male", NRC: "567890/12/1",
			ProgrammeOfStudy: "LLB Law", DepartmentCode: "LAW",
			ModeOfStudy: "Full-time", Intake: "January 2024", YearOfStudy: 2,
			Status: "enrolled", EnrollmentStatus: "active", CurrentYear: 2, CurrentSemester: 2, GPA: 3.5,
			ShouldEnroll: true,
		},
		// Graduated Students
		{
			FirstName: "Sarah", LastName: "Lungu", Email: "sarah.lungu@student.unidis.com",
			PhoneNumber: "+260922678901", Gender: "Female", NRC: "678901/23/1",
			ProgrammeOfStudy: "BSc Computer Science", DepartmentCode: "CS",
			ModeOfStudy: "Full-time", Intake: "January 2020", YearOfStudy: 4,
			Status: "enrolled", EnrollmentStatus: "graduated", CurrentYear: 4, CurrentSemester: 2, GPA: 3.85,
			ShouldEnroll: true,
		},
		{
			FirstName: "David", LastName: "Sakala", Email: "david.sakala@student.unidis.com",
			PhoneNumber: "+260911789012", Gender: "Male", NRC: "789012/34/1",
			ProgrammeOfStudy: "MBA Business Administration", DepartmentCode: "BA",
			ModeOfStudy: "Part-time", Intake: "January 2021", YearOfStudy: 3,
			Status: "enrolled", EnrollmentStatus: "graduated", CurrentYear: 3, CurrentSemester: 2, GPA: 3.45,
			ShouldEnroll: true,
		},
		// Suspended Student
		{
			FirstName: "Michael", LastName: "Nkhoma", Email: "michael.nkhoma@student.unidis.com",
			PhoneNumber: "+260900890123", Gender: "Male", NRC: "890123/45/1",
			ProgrammeOfStudy: "BEng Mechanical Engineering", DepartmentCode: "ENG",
			ModeOfStudy: "Full-time", Intake: "January 2023", YearOfStudy: 2,
			Status: "enrolled", EnrollmentStatus: "suspended", CurrentYear: 2, CurrentSemester: 1, GPA: 2.1,
			ShouldEnroll: true,
		},
		// Pending Applications
		{
			FirstName: "Alice", LastName: "Mutale", Email: "alice.mutale@example.com",
			PhoneNumber: "+260977901234", Gender: "Female", NRC: "901234/56/1",
			ProgrammeOfStudy: "MBCHB Medicine and Surgery", DepartmentCode: "MED",
			ModeOfStudy: "Full-time", Intake: "January 2026", YearOfStudy: 1,
			Status: "pending", ShouldEnroll: false,
		},
		{
			FirstName: "Robert", LastName: "Chiluba", Email: "robert.chiluba@example.com",
			PhoneNumber: "+260966012345", Gender: "Male", NRC: "012345/67/1",
			ProgrammeOfStudy: "BSc Computer Science", DepartmentCode: "CS",
			ModeOfStudy: "Full-time", Intake: "January 2026", YearOfStudy: 1,
			Status: "pending", ShouldEnroll: false,
		},
		// Under Review Applications
		{
			FirstName: "Patricia", LastName: "Mulenga", Email: "patricia.mulenga@example.com",
			PhoneNumber: "+260955123456", Gender: "Female", NRC: "112233/44/1",
			ProgrammeOfStudy: "Bachelor of Education", DepartmentCode: "EDU",
			ModeOfStudy: "Part-time", Intake: "January 2026", YearOfStudy: 1,
			Status: "under_review", ShouldEnroll: false,
		},
		// Approved but Not Yet Enrolled
		{
			FirstName: "Joseph", LastName: "Mbewe", Email: "joseph.mbewe@example.com",
			PhoneNumber: "+260944234567", Gender: "Male", NRC: "223344/55/1",
			ProgrammeOfStudy: "LLB Law", DepartmentCode: "LAW",
			ModeOfStudy: "Full-time", Intake: "January 2026", YearOfStudy: 1,
			Status: "approved", ShouldEnroll: false,
		},
		// Rejected Application
		{
			FirstName: "Elizabeth", LastName: "Nyirenda", Email: "elizabeth.nyirenda@example.com",
			PhoneNumber: "+260933345678", Gender: "Female", NRC: "334455/66/1",
			ProgrammeOfStudy: "MBCHB Medicine and Surgery", DepartmentCode: "MED",
			ModeOfStudy: "Full-time", Intake: "January 2026", YearOfStudy: 1,
			Status: "rejected", ShouldEnroll: false,
		},
	}

	// Create users, applications, and students
	for i, data := range studentsData {
		// Create user account
		rRoleID:          studentRole.ID,
			eferralCode := fmt.Sprintf("STU%s%04d", strings.ToUpper(data.LastName[:3]), i+1)
		user := models.User{
			Email:           data.Email,
			PasswordHash:    "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
			FirstName:       data.FirstName,
			LastName:        data.LastName,
			AccountType:     models.AccountTypeStudent,
			IsActive:        true,
			IsVerified:      data.Status == "enrolled" || data.Status == "approved",
			AssignedRegions: "[]",
			ContactNumber:   data.PhoneNumber,
			NRC:             data.NRC,
			Gender:          data.Gender,
			DateOfBirth:     time.Date(2000, 1, 15, 0, 0, 0, 0, time.UTC),
			MyReferralCode:  referralCode,
		}

		if err := db.Create(&user).Error; err != nil {
			logger.Errorf("Failed to create user %s: %v", data.Email, err)
			continue
		}

		// Get department
		dept, found := deptMap[data.DepartmentCode]
		if !found {
			logger.Errorf("Department not found: %s", data.DepartmentCode)
			continue
		}

		// Create application
		application := models.Application{
			UserID:           user.ID,
			FirstName:        data.FirstName,
			LastName:         data.LastName,
			Email:            data.Email,
			PhoneNumber:      data.PhoneNumber,
			DateOfBirth:      time.Date(2000, 1, 15, 0, 0, 0, 0, time.UTC),
			Gender:           data.Gender,
			NRC:              data.NRC,
			ProgrammeOfStudy: data.ProgrammeOfStudy,
			ModeOfStudy:      data.ModeOfStudy,
			YearOfStudy:      data.YearOfStudy,
			Intake:           data.Intake,
			Status:           data.Status,
			DepartmentID:     &dept.ID,
			Nationality:      "Zambian",
		}

		if err := db.Create(&application).Error; err != nil {
			logger.Errorf("Failed to create application for %s: %v", data.Email, err)
			continue
		}

		// Create enrolled student if applicable
		if data.ShouldEnroll {
			studentID := generateStudentID(data.DepartmentCode, data.Intake, i+1)
			student := models.Student{
				UserID:                 user.ID,
				ApplicationID:          &application.ID,
				StudentID:              studentID,
				EnrollmentStatus:       data.EnrollmentStatus,
				CurrentYear:            data.CurrentYear,
				CurrentSemester:        data.CurrentSemester,
				GPA:                    data.GPA,
				EnrollmentDate:         application.CreatedAt,
				ExpectedGraduationDate: nil, // Can be calculated
			}

			if err := db.Create(&student).Error; err != nil {
				logger.Errorf("Failed to create student for %s: %v", data.Email, err)
				continue
			}
		}
	}

	logger.Info("Successfully seeded student dummy data")
	return nil
}

// generateStudentID creates a student registration number
// Format: UNIDIS-{YEAR}-{DEPT}-{NUMBER}
func generateStudentID(deptCode, intake string, number int) string {
	// Extract year from intake (e.g., "January 2024" -> "2024")
	year := "2024"
	if len(intake) > 4 {
		year = intake[len(intake)-4:]
	}
	return fmt.Sprintf("UNIDIS-%s-%s-%05d", year, deptCode, number)
}

// seedDocumentData creates realistic dummy documents for the document library
func seedDocumentData(db *gorm.DB, logger *zap.SugaredLogger) error {
	// Check if documents already exist
	var docCount int64
	db.Model(&models.Document{}).Count(&docCount)
	if docCount > 0 {
		logger.Info("Document data already seeded, skipping.")
		return nil
	}

	// Get admin user to assign as document owner
	var adminUser models.User
	if err := db.Where("email = ?", "admin@unidis.org").First(&adminUser).Error; err != nil {
		logger.Errorf("Admin user not found, cannot seed documents: %v", err)
		return err
	}

	// Get departments
	var departments []models.Department
	if err := db.Find(&departments).Error; err != nil {
		logger.Errorf("Failed to fetch departments: %v", err)
		return err
	}

	if len(departments) == 0 {
		logger.Warn("No departments found, skipping document seeding")
		return nil
	}

	// Create a map for easy department lookup
	deptMap := make(map[string]models.Department)
	for _, dept := range departments {
		deptMap[dept.Code] = dept
	}

	// Define realistic documents for a university
	type DocumentData struct {
		Title           string
		Description     string
		DocumentType    string
		Category        string
		Tags            []string
		FileName        string
		FileType        string
		FileSize        int64
		VisibilityLevel string
		Status          string
		DepartmentCode  string
	}

	documentsData := []DocumentData{
		// Policies
		{
			Title:           "Student Code of Conduct 2026",
			Description:     "Official code of conduct and disciplinary procedures for all registered students",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"conduct", "discipline", "students", "regulations"},
			FileName:        "student-code-of-conduct-2026.pdf",
			FileType:        "pdf",
			FileSize:        2457600, // ~2.4 MB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Academic Integrity and Plagiarism Policy",
			Description:     "Guidelines on academic honesty, citation requirements, and penalties for academic misconduct",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"plagiarism", "academic integrity", "research ethics"},
			FileName:        "academic-integrity-policy.pdf",
			FileType:        "pdf",
			FileSize:        1843200, // ~1.8 MB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "CS",
		},
		{
			Title:           "Financial Aid and Scholarship Guidelines 2026",
			Description:     "Comprehensive guide to applying for financial aid, scholarships, and bursaries",
			DocumentType:    "policy",
			Category:        "financial",
			Tags:            []string{"financial aid", "scholarships", "bursaries", "fees"},
			FileName:        "financial-aid-guidelines-2026.pdf",
			FileType:        "pdf",
			FileSize:        3145728, // ~3 MB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "BA",
		},
		{
			Title:           "Human Resources Leave Policy",
			Description:     "Annual leave, sick leave, and special leave entitlements for university staff",
			DocumentType:    "policy",
			Category:        "hr",
			Tags:            []string{"leave", "hr", "staff benefits"},
			FileName:        "hr-leave-policy.pdf",
			FileType:        "pdf",
			FileSize:        1572864, // ~1.5 MB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "ADM",
		},

		// Reports
		{
			Title:           "Q4 2025 Financial Report",
			Description:     "Quarterly financial statements and budget analysis for October-December 2025",
			DocumentType:    "report",
			Category:        "financial",
			Tags:            []string{"financial report", "quarterly", "budget", "2025"},
			FileName:        "q4-2025-financial-report.pdf",
			FileType:        "pdf",
			FileSize:        5242880, // ~5 MB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "BA",
		},
		{
			Title:           "2025 Annual Academic Performance Report",
			Description:     "Comprehensive analysis of student performance, graduation rates, and program effectiveness",
			DocumentType:    "report",
			Category:        "academic",
			Tags:            []string{"academic", "performance", "annual report", "2025"},
			FileName:        "2025-annual-academic-report.pdf",
			FileType:        "pdf",
			FileSize:        8388608, // ~8 MB
			VisibilityLevel: "department",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Computer Science Department Annual Report 2025",
			Description:     "Research output, student enrollments, faculty achievements, and departmental activities",
			DocumentType:    "report",
			Category:        "academic",
			Tags:            []string{"computer science", "department", "annual", "research"},
			FileName:        "cs-department-annual-2025.pdf",
			FileType:        "pdf",
			FileSize:        4194304, // ~4 MB
			VisibilityLevel: "department",
			Status:          "active",
			DepartmentCode:  "CS",
		},
		{
			Title:           "Engineering Accreditation Self-Study Report",
			Description:     "Comprehensive self-assessment for ABET accreditation renewal",
			DocumentType:    "report",
			Category:        "academic",
			Tags:            []string{"accreditation", "ABET", "engineering", "quality assurance"},
			FileName:        "engineering-accreditation-report.pdf",
			FileType:        "pdf",
			FileSize:        12582912, // ~12 MB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "ENG",
		},

		// Forms
		{
			Title:           "Student Enrollment Form 2026",
			Description:     "Official enrollment form for new and returning students",
			DocumentType:    "form",
			Category:        "administrative",
			Tags:            []string{"enrollment", "form", "students", "registration"},
			FileName:        "student-enrollment-form-2026.pdf",
			FileType:        "pdf",
			FileSize:        524288, // ~512 KB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Leave Application Form",
			Description:     "Standard form for staff to apply for various types of leave",
			DocumentType:    "form",
			Category:        "hr",
			Tags:            []string{"leave", "form", "hr", "staff"},
			FileName:        "leave-application-form.docx",
			FileType:        "docx",
			FileSize:        327680, // ~320 KB
			VisibilityLevel: "department",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Course Registration Form - Spring 2026",
			Description:     "Form for students to register for courses in the Spring 2026 semester",
			DocumentType:    "form",
			Category:        "academic",
			Tags:            []string{"course registration", "form", "spring 2026"},
			FileName:        "course-registration-spring-2026.pdf",
			FileType:        "pdf",
			FileSize:        409600, // ~400 KB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},

		// Memos
		{
			Title:           "COVID-19 Campus Safety Update - February 2026",
			Description:     "Updated health and safety protocols for campus operations",
			DocumentType:    "memo",
			Category:        "administrative",
			Tags:            []string{"covid-19", "health", "safety", "campus"},
			FileName:        "covid-update-feb-2026.pdf",
			FileType:        "pdf",
			FileSize:        262144, // ~256 KB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Spring Semester Exam Schedule Memo",
			Description:     "Notification of examination dates and procedures for Spring 2026",
			DocumentType:    "memo",
			Category:        "academic",
			Tags:            []string{"exams", "schedule", "spring 2026"},
			FileName:        "spring-2026-exam-schedule.pdf",
			FileType:        "pdf",
			FileSize:        196608, // ~192 KB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Budget Allocation Changes Memo",
			Description:     "Notification of revised departmental budget allocations for fiscal year 2026",
			DocumentType:    "memo",
			Category:        "financial",
			Tags:            []string{"budget", "finance", "allocation"},
			FileName:        "budget-allocation-2026.pdf",
			FileType:        "pdf",
			FileSize:        229376, // ~224 KB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "BA",
		},

		// Minutes
		{
			Title:           "Senate Meeting Minutes - January 15, 2026",
			Description:     "Official minutes from the university senate meeting covering curriculum changes and policy updates",
			DocumentType:    "minutes",
			Category:        "administrative",
			Tags:            []string{"senate", "meeting", "minutes", "governance"},
			FileName:        "senate-minutes-2026-01-15.pdf",
			FileType:        "pdf",
			FileSize:        983040, // ~960 KB
			VisibilityLevel: "department",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Faculty Board Meeting Minutes - December 10, 2025",
			Description:     "Minutes from faculty board discussing teaching evaluations and hiring decisions",
			DocumentType:    "minutes",
			Category:        "academic",
			Tags:            []string{"faculty", "meeting", "board", "academic"},
			FileName:        "faculty-board-minutes-2025-12-10.pdf",
			FileType:        "pdf",
			FileSize:        655360, // ~640 KB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "CS",
		},
		{
			Title:           "Student Council Meeting Minutes - January 20, 2026",
			Description:     "Minutes from student council meeting on campus activities and student welfare",
			DocumentType:    "minutes",
			Category:        "administrative",
			Tags:            []string{"student council", "meeting", "students"},
			FileName:        "student-council-minutes-2026-01-20.pdf",
			FileType:        "pdf",
			FileSize:        524288, // ~512 KB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},

		// Additional Documents
		{
			Title:           "Research Ethics Guidelines",
			Description:     "Ethical guidelines and approval procedures for conducting research involving human subjects",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"research", "ethics", "guidelines", "human subjects"},
			FileName:        "research-ethics-guidelines.pdf",
			FileType:        "pdf",
			FileSize:        2097152, // ~2 MB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "MED",
		},
		{
			Title:           "Library Access and Usage Policy",
			Description:     "Rules and procedures for accessing library resources, borrowing limits, and digital databases",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"library", "resources", "access"},
			FileName:        "library-access-policy.pdf",
			FileType:        "pdf",
			FileSize:        1310720, // ~1.3 MB
			VisibilityLevel: "public",
			Status:          "active",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "IT Security and Data Protection Policy",
			Description:     "Cybersecurity measures, data protection protocols, and acceptable use of university IT systems",
			DocumentType:    "policy",
			Category:        "administrative",
			Tags:            []string{"IT", "security", "data protection", "cybersecurity"},
			FileName:        "it-security-policy.pdf",
			FileType:        "pdf",
			FileSize:        2621440, // ~2.5 MB
			VisibilityLevel: "restricted",
			Status:          "active",
			DepartmentCode:  "CS",
		},
		{
			Title:           "Campus Facilities Maintenance Report Q1 2026",
			Description:     "Quarterly report on campus infrastructure maintenance, repairs, and upgrades",
			DocumentType:    "report",
			Category:        "administrative",
			Tags:            []string{"facilities", "maintenance", "infrastructure", "Q1"},
			FileName:        "facilities-maintenance-q1-2026.pdf",
			FileType:        "pdf",
			FileSize:        3670016, // ~3.5 MB
			VisibilityLevel: "department",
			Status:          "active",
			DepartmentCode:  "ADM",
		},

		// Archived Documents
		{
			Title:           "2024 Admission Guidelines (Archived)",
			Description:     "Historical record of admission criteria and procedures for 2024",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"admission", "archived", "2024", "historical"},
			FileName:        "admission-guidelines-2024.pdf",
			FileType:        "pdf",
			FileSize:        1572864, // ~1.5 MB
			VisibilityLevel: "public",
			Status:          "archived",
			DepartmentCode:  "ADM",
		},
		{
			Title:           "Old Examination Regulations (Superseded)",
			Description:     "Previous examination rules that have been replaced by updated policies",
			DocumentType:    "policy",
			Category:        "academic",
			Tags:            []string{"archived", "exams", "regulations", "superseded"},
			FileName:        "old-exam-regulations.pdf",
			FileType:        "pdf",
			FileSize:        1048576, // ~1 MB
			VisibilityLevel: "department",
			Status:          "archived",
			DepartmentCode:  "ADM",
		},
	}

	// Create documents
	for _, data := range documentsData {
		// Find department
		dept, found := deptMap[data.DepartmentCode]
		if !found {
			// Try to find by code in database
			if err := db.Where("code = ?", data.DepartmentCode).First(&dept).Error; err != nil {
				logger.Warnf("Department not found for code %s, skipping document: %s", data.DepartmentCode, data.Title)
				continue
			}
		}

		// Create realistic file path (MinIO structure)
		filePath := fmt.Sprintf("documents/%s/%s", dept.Code, data.FileName)
		fileURL := fmt.Sprintf("http://localhost:9000/unidis/%s", filePath)

		doc := models.Document{
			TenantID:         "unilus_meta", // Using default tenant
			DepartmentID:     &dept.ID,
			OwnerID:          adminUser.ID,
			Title:            data.Title,
			Description:      data.Description,
			DocumentType:     data.DocumentType,
			Category:         data.Category,
			Tags:             data.Tags,
			FilePath:         filePath,
			FileURL:          fileURL,
			FileName:         data.FileName,
			FileSize:         data.FileSize,
			FileType:         data.FileType,
			FileHash:         fmt.Sprintf("sha256_%d", time.Now().UnixNano()), // Mock hash
			VisibilityLevel:  data.VisibilityLevel,
			Status:           data.Status,
			Version:          1,
			CreatedByID:      adminUser.ID,
			IsEncrypted:      false,
			DownloadCount:    0,
			ViewCount:        0,
		}

		if err := db.Create(&doc).Error; err != nil {
			logger.Errorf("Failed to create document %s: %v", data.Title, err)
			continue
		}
	}

	logger.Info("Successfully seeded document dummy data")
	return nil
}
