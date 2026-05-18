package documents

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// handler delegates all operations to the legacy DocumentHandler.
// This satisfies the documents.Handler interface while the full logic migration
// (service.go + independent handler.go) happens incrementally.
type handler struct {
	legacy *handlers.DocumentHandler
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

func (h *handler) CreateDocument(c echo.Context) error   { return h.legacy.CreateDocument(c) }
func (h *handler) ListDocuments(c echo.Context) error    { return h.legacy.ListDocuments(c) }
func (h *handler) GetDocument(c echo.Context) error      { return h.legacy.GetDocument(c) }
func (h *handler) UpdateDocument(c echo.Context) error   { return h.legacy.UpdateDocument(c) }
func (h *handler) DeleteDocument(c echo.Context) error   { return h.legacy.DeleteDocument(c) }
func (h *handler) GetVersions(c echo.Context) error      { return h.legacy.GetVersions(c) }
func (h *handler) CreateVersion(c echo.Context) error    { return h.legacy.CreateVersion(c) }
func (h *handler) DownloadDocument(c echo.Context) error { return h.legacy.DownloadDocument(c) }
func (h *handler) GetDocumentAccessLogs(c echo.Context) error {
	return h.legacy.GetDocumentAccessLogs(c)
}
