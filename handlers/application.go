package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ApplicationHandler struct {
	appService    *services.ApplicationService
	uploadService *services.UploadService
	logger        *zap.SugaredLogger
}

func NewApplicationHandler(appService *services.ApplicationService, uploadService *services.UploadService, logger *zap.SugaredLogger) *ApplicationHandler {
	return &ApplicationHandler{
		appService:    appService,
		uploadService: uploadService,
		logger:        logger,
	}
}

func (h *ApplicationHandler) ListApplications(c echo.Context) error {
	status := c.QueryParam("status")

	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		// Public or unauthenticated (though middleware should catch this)
		return h.appServiceList(c, db, status, nil)
	}

	return h.appServiceList(c, db, status, actor)
}

func (h *ApplicationHandler) appServiceList(c echo.Context, db *gorm.DB, status string, actor *models.User) error {
	apps, err := h.appService.ListApplications(db, status, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	// Set full URLs for documents
	for i := range apps {
		// Use stored bucket, or fallback to current tenant's bucket for legacy data
		bucket := apps[i].Bucket
		if bucket == "" {
			// Legacy data - try common bucket names
			bucket = "unionnexus-uploads"
		}
		if apps[i].NRCFront != "" {
			apps[i].NRCFront = h.uploadService.GetFileURL(bucket, apps[i].NRCFront)
		}
		if apps[i].NRCBack != "" {
			apps[i].NRCBack = h.uploadService.GetFileURL(bucket, apps[i].NRCBack)
		}
		if apps[i].ApplicantSignature != "" {
			apps[i].ApplicantSignature = h.uploadService.GetFileURL(bucket, apps[i].ApplicantSignature)
		}
	}

	return c.JSON(http.StatusOK, response.Success(apps))
}

func (h *ApplicationHandler) GetApplication(c echo.Context) error {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	app, err := h.appService.GetApplicationByID(db, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Application not found"))
	}

	// Use stored bucket, or fallback for legacy data
	bucket := app.Bucket
	if bucket == "" {
		// Legacy data - try common bucket names
		bucket = "unionnexus-uploads"
	}

	// Set full URLs for documents
	if app.NRCFront != "" {
		app.NRCFront = h.uploadService.GetFileURL(bucket, app.NRCFront)
	}
	if app.NRCBack != "" {
		app.NRCBack = h.uploadService.GetFileURL(bucket, app.NRCBack)
	}
	if app.ApplicantSignature != "" {
		app.ApplicantSignature = h.uploadService.GetFileURL(bucket, app.ApplicantSignature)
	}

	return c.JSON(http.StatusOK, response.Success(app))
}

func (h *ApplicationHandler) ApproveApplication(c echo.Context) error {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	user, err := h.appService.ApproveApplication(db, id)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Application approved and user created", user))
}

func (h *ApplicationHandler) RejectApplication(c echo.Context) error {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	if err := h.appService.RejectApplication(db, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Application rejected", nil))
}

// CreateApplication handles public membership application submission
func (h *ApplicationHandler) CreateApplication(c echo.Context) error {
	// Parse Multipart Form
	if err := c.Request().ParseMultipartForm(20 << 20); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Failed to parse form data"))
	}

	tenantID := c.Get("tenantID").(string)
	// Sanitize tenant ID for bucket name (no underscores allowed in S3/MinIO buckets)
	bucket := strings.ReplaceAll(tenantID, "_", "-") + "-uploads"

	// Manual binding for clarity with multipart form
	app := models.JoinApplication{
		School:           c.FormValue("school"),
		POBox:            c.FormValue("po_box"),
		District:         c.FormValue("district"),
		Province:         c.FormValue("province"),
		FirstName:        c.FormValue("full_name"),
		Email:            c.FormValue("email"),
		ContactNumber:    c.FormValue("contact_number"),
		NRC:              c.FormValue("nrc"),
		TSManNo:          c.FormValue("ts_man_no"),
		EmploymentNo:     c.FormValue("employment_no"),
		SalaryScale:      c.FormValue("salary_scale"),
		PreviousUnion:    c.FormValue("previous_union"),
		PayPoint:         c.FormValue("pay_point"),
		PayPointDistrict: c.FormValue("pay_point_district"),
		ReasonForJoining: c.FormValue("reason_for_joining"),
		PasswordHash:     c.FormValue("password"), // Pass raw password as PasswordHash temp, service will hash it
		ReferralCode:     c.FormValue("referral_code"),
	}

	// Handle File Uploads
	upload := func(fieldName, folder string) (string, error) {
		file, header, err := c.Request().FormFile(fieldName)
		if err != nil {
			if err == http.ErrMissingFile {
				return "", nil
			}
			return "", err
		}
		defer file.Close()
		return h.uploadService.UploadFile(file, header, bucket, folder)
	}

	var err error
	app.Bucket = bucket
	app.NRCFront, err = upload("nrc_front", "nrcs")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to upload NRC Front: "+err.Error()))
	}

	app.NRCBack, err = upload("nrc_back", "nrcs")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to upload NRC Back: "+err.Error()))
	}

	app.ApplicantSignature, err = upload("applicant_signature", "signatures")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to upload Signature: "+err.Error()))
	}

	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	newApp, err := h.appService.CreateApplication(db, app)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Application submitted successfully", map[string]interface{}{
		"application_id": newApp.ID,
	}))
}
