package documents

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines HTTP handlers for the documents domain.
// Each method maps directly to a route in setupDocumentRoutes.
type Handler interface {
	CreateDocument(c echo.Context) error
	ListDocuments(c echo.Context) error
	GetDocument(c echo.Context) error
	UpdateDocument(c echo.Context) error
	DeleteDocument(c echo.Context) error
	GetVersions(c echo.Context) error
	CreateVersion(c echo.Context) error
	DownloadDocument(c echo.Context) error
	GetDocumentAccessLogs(c echo.Context) error
}

// NewHandler wraps the legacy DocumentHandler to satisfy the Handler interface.
// During Phase 4 this is a delegation shim; logic migrates fully in Phase 6.
func NewHandler(legacy *handlers.DocumentHandler) Handler {
	return &handler{legacy: legacy}
}
