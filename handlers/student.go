package handlers

import (
	"backend/models"
	"backend/services"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type StudentHandler struct {
	studentService *services.StudentService
	logger         *zap.SugaredLogger
}

func NewStudentHandler(studentService *services.StudentService, logger *zap.SugaredLogger) *StudentHandler {
	return &StudentHandler{studentService: studentService, logger: logger}
}

// Apply handles POST /api/v1/students/apply
func (h *StudentHandler) Apply(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	var req struct {
		models.Application
		Password string `json:"password"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid input"})
	}

	// Validate required fields
	if req.Email == "" || req.Password == "" || req.FirstName == "" || req.LastName == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Missing required fields"})
	}

	app, err := h.studentService.CreateApplication(tenantDB, &req.Application, req.Password)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusCreated, app)
}

// ListApplications handles GET /api/v1/students/applications
func (h *StudentHandler) ListApplications(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	status := c.QueryParam("status")
	programme := c.QueryParam("programme")

	apps, err := h.studentService.ListApplications(tenantDB, status, programme)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, apps)
}

// GetApplication handles GET /api/v1/students/applications/:id
func (h *StudentHandler) GetApplication(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
	}

	app, err := h.studentService.GetApplication(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "Application not found"})
	}

	return c.JSON(http.StatusOK, app)
}

// GetMyApplication handles GET /api/v1/students/my-application
func (h *StudentHandler) GetMyApplication(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userID := c.Get("user_id").(uuid.UUID)

	app, err := h.studentService.GetApplicationByUserID(tenantDB, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.JSON(http.StatusNotFound, map[string]string{"error": "Application not found"})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, app)
}

// UpdateApplicationStatus handles PUT /api/v1/students/applications/:id/status
func (h *StudentHandler) UpdateApplicationStatus(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
	}
	reviewerID := c.Get("user_id").(uuid.UUID)

	var req struct {
		Status  string `json:"status"`
		Comment string `json:"comment"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid input"})
	}

	app, err := h.studentService.UpdateApplicationStatus(tenantDB, id, req.Status, req.Comment, reviewerID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, app)
}

// ApproveApplication handles POST /api/v1/students/applications/:id/approve
func (h *StudentHandler) ApproveApplication(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
	}
	approverID := c.Get("user_id").(uuid.UUID)

	student, err := h.studentService.ApproveApplication(tenantDB, id, approverID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, student)
}

// ListStudents handles GET /api/v1/students
func (h *StudentHandler) ListStudents(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	prog := c.QueryParam("programme")

	students, err := h.studentService.ListStudents(tenantDB, prog)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, students)
}

// GetStudent handles GET /api/v1/students/:id
func (h *StudentHandler) GetStudent(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
	}

	student, err := h.studentService.GetStudent(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "Student not found"})
	}

	return c.JSON(http.StatusOK, student)
}
