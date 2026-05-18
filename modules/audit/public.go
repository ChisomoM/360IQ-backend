package audit

import (
	"github.com/labstack/echo/v4"
)

// Handler defines the audit module interface
type Handler interface {
	CreateLog(c echo.Context) error
	ListLogs(c echo.Context) error
}

// NewHandler creates a new audit handler with its service
func NewHandler(service *Service) Handler {
	return &handler{service: service}
}
