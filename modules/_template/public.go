package MODULENAME

import (
	"backend/global"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service is the public interface for MODULENAME operations.
// All methods receive db *gorm.DB as the first parameter (scoped by TenantMiddleware).
type Service interface {
	Create(db *gorm.DB, req CreateRequest) (*EntityDTO, error)
	Get(db *gorm.DB, id string) (*EntityDTO, error)
	List(db *gorm.DB) ([]*EntityDTO, error)
	Update(db *gorm.DB, id string, req CreateRequest) (*EntityDTO, error)
	Delete(db *gorm.DB, id string) error
}

// Handler is the public interface for HTTP handlers.
type Handler interface {
	Create(c echo.Context) error
	Get(c echo.Context) error
	List(c echo.Context) error
	Update(c echo.Context) error
	Delete(c echo.Context) error
}

// NewService creates a new MODULENAME service with access to shared infrastructure.
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler creates a new MODULENAME HTTP handler with access to the service.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
