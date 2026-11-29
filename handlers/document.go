package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type DocumentHandler struct {
	documentService *services.DocumentService
	uploadService   *services.UploadService

	// OnFileStored, when set, is called after a document or a new version is
	// saved (main.go uses it to extract the text in the background).
	OnFileStored func(tenantID string, documentID uuid.UUID)
}

func (h *DocumentHandler) fileStored(tenantID string, documentID uuid.UUID) {
	if h.OnFileStored != nil {
		h.OnFileStored(tenantID, documentID)
	}
}

func NewDocumentHandler(documentService *services.DocumentService, uploadService *services.UploadService) *DocumentHandler {
	return &DocumentHandler{
		documentService: documentService,
		uploadService:   uploadService,
	}
}

// CreateDocument handles uploading and creating a new document
// POST /api/v1/documents
func (h *DocumentHandler) CreateDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)
	tenantID := c.Get("tenantID").(string)

	// Parse file
	file, header, err := c.Request().FormFile("file")
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("File is required"))
	}
	defer file.Close()

	// Upload to MinIO
	// Logic: Use tenantID and department as bucket/folder
	deptIDStr := c.FormValue("department_id")
	deptIDsStrs := c.Request().Form["department_ids[]"]
	// Also support comma-separated or single-value department_ids (non-array form encoding)
	if len(deptIDsStrs) == 0 {
		if v := c.FormValue("department_ids"); v != "" {
			deptIDsStrs = []string{v}
		}
	}

	// Determine primary department for folder routing (first valid ID wins)
	primaryDeptStr := deptIDStr
	if primaryDeptStr == "" && len(deptIDsStrs) > 0 {
		primaryDeptStr = deptIDsStrs[0]
	}

	folder := "documents"
	if primaryDeptStr != "" {
		folder = fmt.Sprintf("departments/%s", primaryDeptStr)
	}

	fileHash, err := services.HashFile(file)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to read file"))
	}

	filePath, err := h.uploadService.UploadFile(file, header, tenantID, folder)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(fmt.Sprintf("Failed to upload file: %v", err)))
	}

	fileURL := h.uploadService.GetFileURL(tenantID, filePath)

	// Map form values to Document model
	doc := models.Document{
		TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
		Title:           c.FormValue("title"),
		Description:     c.FormValue("description"),
		DocumentType:    c.FormValue("document_type"),
		Category:        c.FormValue("category"),
		FilePath:        filePath,
		FileURL:         fileURL,
		FileName:        header.Filename,
		FileSize:        header.Size,
		FileHash:        fileHash,
		FileType:        header.Header.Get("Content-Type"),
		OwnerID:         actorID,
		CreatedByID:     actorID,
		VisibilityLevel: c.FormValue("visibility_level"),
	}

	// Parsing tags from JSON
	tagsVal := c.FormValue("tags")
	if tagsVal != "" {
		_ = json.Unmarshal([]byte(tagsVal), &doc.Tags)
	}

	// Parsing encryption
	if isEnc := c.FormValue("is_encrypted"); isEnc != "" {
		b, _ := strconv.ParseBool(isEnc)
		doc.IsEncrypted = b
	}

	// Resolve department IDs — support both legacy department_id and new department_ids[]
	var allDeptIDs []uuid.UUID
	var primaryDeptID uuid.UUID

	for _, raw := range deptIDsStrs {
		if id, err := uuid.Parse(raw); err == nil {
			allDeptIDs = append(allDeptIDs, id)
		}
	}
	// Fallback: legacy single department_id field
	if len(allDeptIDs) == 0 && deptIDStr != "" {
		if id, err := uuid.Parse(deptIDStr); err == nil {
			allDeptIDs = append(allDeptIDs, id)
		}
	}
	if len(allDeptIDs) > 0 {
		primaryDeptID = allDeptIDs[0]
		doc.DepartmentID = &primaryDeptID
	}

	// Create record
	if err := h.documentService.CreateDocument(tenantDB, &doc); err != nil {
		c.Logger().Errorf("CreateDocument DB error: %v", err)
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to save document metadata"))
	}

	// Write department associations to the join table
	if len(allDeptIDs) > 0 {
		if err := h.documentService.SetDocumentDepartments(tenantDB, tenantID, doc.ID, allDeptIDs, primaryDeptID); err != nil {
			c.Logger().Errorf("SetDocumentDepartments error: %v", err)
			// Non-fatal: document is created; log and continue
		}
	}

	h.fileStored(tenantID, doc.ID)
	return c.JSON(http.StatusCreated, response.Success(doc))
}

// ListDocuments returns a list of documents with filtering and scoping
// GET /api/v1/documents
func (h *DocumentHandler) ListDocuments(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	// Get actor for scoping (already fetched by RBAC middleware)
	actor, ok := c.Get("user").(*models.User)
	if !ok || actor == nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Extract filters
	filters := make(map[string]interface{})
	filters["department_id"] = c.QueryParam("department_id")
	filters["document_type"] = c.QueryParam("document_type")
	filters["status"] = c.QueryParam("status")
	filters["category"] = c.QueryParam("category")
	filters["search"] = c.QueryParam("search")

	docs, err := h.documentService.ListDocuments(tenantDB, tenantID, filters, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list documents"))
	}

	return c.JSON(http.StatusOK, response.Success(docs))
}

// GetDocument returns details of a single document
// GET /api/v1/documents/:id
func (h *DocumentHandler) GetDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	// Load actor so we can enforce document-level visibility
	actor, ok := c.Get("user").(*models.User)
	if !ok || actor == nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	doc, err := h.documentService.GetDocument(tenantDB, id, []string{"Department", "Owner", "CreatedBy", "Versions", "DocumentDepartments", "DocumentDepartments.Department"})
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	if !services.CanAccessDocument(tenantDB, actor, doc) {
		return c.JSON(http.StatusForbidden, response.Error("You do not have permission to view this document"))
	}

	return c.JSON(http.StatusOK, response.Success(doc))
}

// CreateVersion uploads a new version for an existing document
// POST /api/v1/documents/:id/versions
func (h *DocumentHandler) CreateVersion(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	docID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)
	tenantID := c.Get("tenantID").(string)

	actor, ok := c.Get("user").(*models.User)
	if !ok || actor == nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	doc, err := h.documentService.GetDocument(tenantDB, docID, nil)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	isDesignatedSigner := false
	var sigReq models.SignatureRequest
	if err := tenantDB.Where("document_id = ? AND signer_id = ? AND status IN ?", docID, actor.ID, []string{"pending", "signed"}).First(&sigReq).Error; err == nil {
		isDesignatedSigner = true
	}

	// Check if user has manage_documents permission
	hasManage := false
	rbacSvc := services.NewRBACService()
	hasManagePerm, _ := rbacSvc.HasPermission(tenantDB, tenantID, actor.ID, "documents.update")
	hasManage = hasManagePerm

	// Must be either a designated signer, have manage_documents permission, or be the document owner
	if !isDesignatedSigner && !hasManage && doc.OwnerID != actor.ID {
		return c.JSON(http.StatusForbidden, response.Error("You do not have permission to upload versions to this document"))
	}

	// Parse file
	file, header, err := c.Request().FormFile("file")
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("File is required"))
	}
	defer file.Close()

	fileHash, err := services.HashFile(file)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to read file"))
	}

	// Upload to MinIO
	// Keep it in the same folder logic if possible or just documents/versions
	filePath, err := h.uploadService.UploadFile(file, header, tenantID, "documents/versions")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to upload file"))
	}

	fileURL := h.uploadService.GetFileURL(tenantID, filePath)

	version := models.DocumentVersion{
		FilePath:     filePath,
		FileURL:      fileURL,
		FileName:     header.Filename,
		FileSize:     header.Size,
		FileHash:     fileHash,
		ChangeNotes:  c.FormValue("change_notes"),
		UploadedByID: actorID,
	}
	version.TenantID = tenantID

	if err := h.documentService.CreateVersion(tenantDB, docID, &version); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create version"))
	}

	h.fileStored(tenantID, docID)
	return c.JSON(http.StatusCreated, response.Success(version))
}

// DeleteDocument soft-deletes a document
// DELETE /api/v1/documents/:id
func (h *DocumentHandler) DeleteDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	// Verify the document exists and belongs to this tenant
	tenantID := c.Get("tenantID").(string)
	var doc models.Document
	if err := tenantDB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&doc).Error; err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	if err := h.documentService.DeleteDocument(tenantDB, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete document"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Document deleted successfully", nil))
}

// UpdateDocument updates the metadata of an existing document
// PATCH /api/v1/documents/:id
func (h *DocumentHandler) UpdateDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	tenantID := c.Get("tenantID").(string)
	var doc models.Document
	if err := tenantDB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&doc).Error; err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	var req struct {
		Title           string   `json:"title"`
		Description     string   `json:"description"`
		VisibilityLevel string   `json:"visibility_level"`
		Status          string   `json:"status"`
		Category        string   `json:"category"`
		DocumentType    string   `json:"document_type"`
		DepartmentIDs   []string `json:"department_ids"`
		PrimaryDeptID   string   `json:"primary_department_id"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	updates := map[string]interface{}{}
	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Description != "" {
		updates["description"] = req.Description
	}
	if req.VisibilityLevel != "" {
		updates["visibility_level"] = req.VisibilityLevel
	}
	if req.Status != "" {
		updates["status"] = req.Status
	}
	if req.Category != "" {
		updates["category"] = req.Category
	}
	if req.DocumentType != "" {
		updates["document_type"] = req.DocumentType
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)
	if actorID != uuid.Nil {
		updates["last_modified_by_id"] = actorID
	}

	if err := h.documentService.UpdateDocument(tenantDB, id, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update document"))
	}

	// Sync department associations if provided
	if len(req.DepartmentIDs) > 0 {
		var deptUUIDs []uuid.UUID
		var primaryUUID uuid.UUID

		for _, raw := range req.DepartmentIDs {
			if parsed, err := uuid.Parse(raw); err == nil {
				deptUUIDs = append(deptUUIDs, parsed)
			}
		}
		if req.PrimaryDeptID != "" {
			primaryUUID, _ = uuid.Parse(req.PrimaryDeptID)
		}
		if primaryUUID == uuid.Nil && len(deptUUIDs) > 0 {
			primaryUUID = deptUUIDs[0]
		}

		if err := h.documentService.SetDocumentDepartments(tenantDB, tenantID, id, deptUUIDs, primaryUUID); err != nil {
			c.Logger().Errorf("SetDocumentDepartments error: %v", err)
		}
	}

	// Return updated document
	var updated models.Document
	tenantDB.First(&updated, id)
	return c.JSON(http.StatusOK, response.Success(updated))
}

// GetVersions returns all versions of a document
// GET /api/v1/documents/:id/versions
func (h *DocumentHandler) GetVersions(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	var versions []models.DocumentVersion
	if err := tenantDB.Preload("UploadedBy").Where("document_id = ?", id).Order("version_number desc").Find(&versions).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch versions"))
	}

	return c.JSON(http.StatusOK, response.Success(versions))
}

// DownloadDocument streams the file for a document directly from MinIO to the client.
// GET /api/v1/documents/:id/download?version_id=<uuid>
func (h *DocumentHandler) DownloadDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok || actor == nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	tenant := c.Get("tenantID").(string)

	doc, err := h.documentService.GetDocument(tenantDB, id, nil)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	if !services.CanAccessDocument(tenantDB, actor, doc) {
		var sigReq models.SignatureRequest
		err := tenantDB.
			Where("document_id = ? AND signer_id = ? AND status IN ?", id, actor.ID, []string{"pending", "signed"}).
			First(&sigReq).Error
		if err != nil {
			return c.JSON(http.StatusForbidden, response.Error("You do not have permission to download this document"))
		}
	}

	// Check if a specific version is requested
	var filePath, fileName, fileType string

	versionIDStr := c.QueryParam("version_id")
	if versionIDStr != "" {
		// Download specific version
		versionID, err := uuid.Parse(versionIDStr)
		if err != nil {
			return c.JSON(http.StatusBadRequest, response.Error("Invalid version ID"))
		}

		var version models.DocumentVersion
		err = tenantDB.Where("id = ? AND document_id = ?", versionID, id).First(&version).Error
		if err != nil {
			return c.JSON(http.StatusNotFound, response.Error("Document version not found"))
		}

		filePath = version.FilePath
		fileName = version.FileName
		fileType = "" // Versions don't store file type separately
	} else {
		// Download current document
		filePath = doc.FilePath
		fileName = doc.FileName
		fileType = doc.FileType
	}

	obj, err := h.uploadService.GetFile(tenant, filePath)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to retrieve file from storage"))
	}
	defer obj.Close()

	info, err := obj.Stat()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to read file metadata"))
	}

	contentType := fileType
	if contentType == "" {
		contentType = info.ContentType
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	if fileName == "" {
		fileName = filePath
	}

	c.Response().Header().Set(echo.HeaderContentDisposition, fmt.Sprintf(`attachment; filename="%s"`, fileName))
	c.Response().Header().Set("Content-Length", fmt.Sprintf("%d", info.Size))

	_, copyErr := io.Copy(c.Response().Writer, obj)
	if copyErr != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to stream file"))
	}

	return nil
}

// GetDocumentAccessLogs returns audit trail of access/modifications to a document
// GET /api/v1/documents/:id/access-logs
func (h *DocumentHandler) GetDocumentAccessLogs(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	docID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	// Verify document exists
	var doc models.Document
	if err := tenantDB.First(&doc, docID).Error; err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	// Get access logs
	var logs []models.DocumentAccessLog
	if err := tenantDB.
		Preload("User").
		Where("document_id = ?", docID).
		Order("created_at DESC").
		Find(&logs).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch access logs"))
	}

	return c.JSON(http.StatusOK, response.Success(logs))
}
