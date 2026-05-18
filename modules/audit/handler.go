package audit

import (
	"backend/pkg/response"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct {
	service *Service
}

var _ Handler = (*handler)(nil)

func (h *handler) CreateLog(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req CreateLogRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Set user ID from context if not provided
	if req.UserID == uuid.Nil {
		userIDStr, ok := c.Get("user_id").(string)
		if ok {
			req.UserID, _ = uuid.Parse(userIDStr)
		}
	}

	tenantID, _ := c.Get("tenantID").(string)

	if err := h.service.CreateLog(tenantDB, tenantID, req, c.RealIP(), c.Request().UserAgent()); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create audit log"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Audit log created", nil))
}

func (h *handler) ListLogs(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	filter := ListLogsFilter{
		Action: c.QueryParam("action"),
		UserID: c.QueryParam("user_id"),
	}

	logs, err := h.service.ListLogs(tenantDB, filter)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch audit logs"))
	}

	return c.JSON(http.StatusOK, response.Success(logs))
}
