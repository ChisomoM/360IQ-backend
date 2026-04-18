package services

import (
	"backend/models"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DocumentService struct {
}

func NewDocumentService() *DocumentService {
	return &DocumentService{}
}

// CreateDocument creates a new document record in the database
func (s *DocumentService) CreateDocument(db *gorm.DB, doc *models.Document) error {
	if doc.TenantID == "" {
		if tenantVal, ok := db.Get("tenant_id"); ok {
			if tenantID, ok := tenantVal.(string); ok {
				doc.TenantID = tenantID
			}
		}
	}

	if doc.TenantID == "" {
		return errors.New("document tenant_id is required")
	}

	if doc.OwnerID == uuid.Nil {
		return errors.New("document owner is required")
	}

	if doc.Title == "" {
		return errors.New("document title is required")
	}

	if doc.FilePath == "" {
		return errors.New("document file path is required")
	}

	return db.Create(doc).Error
}

// GetDocument retrieves a document by ID with optional preloading of relations
func (s *DocumentService) GetDocument(db *gorm.DB, id uuid.UUID, preload []string) (*models.Document, error) {
	var doc models.Document
	query := db.Model(&models.Document{})

	for _, p := range preload {
		query = query.Preload(p)
	}

	if err := query.First(&doc, id).Error; err != nil {
		return nil, err
	}
	return &doc, nil
}

// ListDocuments returns documents based on filters and actor scoping
func (s *DocumentService) ListDocuments(db *gorm.DB, tenantID string, filters map[string]interface{}, actor *models.User) ([]models.Document, error) {
	var docs []models.Document
	query := db.Model(&models.Document{}).Where("tenant_id = ?", tenantID)

	// Apply role-based document visibility scoping
	if actor != nil {
		query = ApplyDocumentVisibilityFilter(query, actor)
	}

	// Apply basic filters
	if deptID, ok := filters["department_id"]; ok && deptID != "" {
		// Use the join table so documents shared to multiple departments are included.
		query = query.Where(
			"EXISTS (SELECT 1 FROM document_departments dd WHERE dd.document_id = documents.id AND dd.department_id = ? AND dd.deleted_at IS NULL)",
			deptID,
		)
	}
	if docType, ok := filters["document_type"]; ok && docType != "" {
		query = query.Where("document_type = ?", docType)
	}
	if status, ok := filters["status"]; ok && status != "" {
		query = query.Where("status = ?", status)
	}
	if ownerID, ok := filters["owner_id"]; ok && ownerID != "" {
		query = query.Where("owner_id = ?", ownerID)
	}
	if category, ok := filters["category"]; ok && category != "" {
		query = query.Where("category = ?", category)
	}

	// Search by title or description
	if search, ok := filters["search"]; ok && search != "" {
		searchTerm := fmt.Sprintf("%%%s%%", search)
		query = query.Where("(title ILIKE ? OR description ILIKE ?)", searchTerm, searchTerm)
	}

	if err := query.Order("created_at desc").Find(&docs).Error; err != nil {
		return nil, err
	}
	return docs, nil
}

// UpdateDocument updates document metadata
func (s *DocumentService) UpdateDocument(db *gorm.DB, id uuid.UUID, updates map[string]interface{}) error {
	return db.Model(&models.Document{}).Where("id = ?", id).Updates(updates).Error
}

// ArchiveDocument marks a document as archived
func (s *DocumentService) ArchiveDocument(db *gorm.DB, id uuid.UUID) error {
	return db.Model(&models.Document{}).Where("id = ?", id).Update("status", "archived").Error
}

// DeleteDocument soft deletes a document (and optionally all its versions)
func (s *DocumentService) DeleteDocument(db *gorm.DB, id uuid.UUID) error {
	// GORM handles soft delete automatically since BaseModel has DeletedAt
	return db.Delete(&models.Document{}, id).Error
}

// SetDocumentDepartments atomically replaces the department associations for a document.
// departmentIDs is the full desired set; primaryID must be one of them (or uuid.Nil for none).
// The documents.department_id column is kept in sync with the primary for backward compatibility.
func (s *DocumentService) SetDocumentDepartments(db *gorm.DB, tenantID string, docID uuid.UUID, departmentIDs []uuid.UUID, primaryID uuid.UUID) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Soft-delete existing rows via GORM (deleted_at is set by the model)
		if err := tx.Where("document_id = ?", docID).Delete(&models.DocumentDepartment{}).Error; err != nil {
			return err
		}

		for _, deptID := range departmentIDs {
			dd := models.DocumentDepartment{
				TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
				DocumentID:      docID,
				DepartmentID:    deptID,
				IsPrimary:       deptID == primaryID,
			}
			if err := tx.Create(&dd).Error; err != nil {
				return err
			}
		}

		// Keep documents.department_id in sync with the primary for backward compatibility.
		if primaryID != uuid.Nil {
			return tx.Model(&models.Document{}).Where("id = ?", docID).Update("department_id", primaryID).Error
		}
		return tx.Model(&models.Document{}).Where("id = ?", docID).Update("department_id", nil).Error
	})
}

// CreateVersion adds a new version for an existing document
func (s *DocumentService) CreateVersion(db *gorm.DB, docID uuid.UUID, version *models.DocumentVersion) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. Get current document to update version number
		var doc models.Document
		if err := tx.First(&doc, docID).Error; err != nil {
			return err
		}

		// 2. Set version details
		nextVersion := doc.Version + 1
		version.DocumentID = docID
		version.VersionNumber = nextVersion

		// 3. Create version record
		if err := tx.Create(version).Error; err != nil {
			return err
		}

		// 4. Update parent document metadata
		updates := map[string]interface{}{
			"version":             nextVersion,
			"file_path":           version.FilePath,
			"file_url":            version.FileURL,
			"file_name":           version.FileName,
			"file_size":           version.FileSize,
			"file_hash":           version.FileHash,
			"last_modified_by_id": version.UploadedByID,
		}

		return tx.Model(&doc).Updates(updates).Error
	})
}

// LogAccess records an access event for a document
func (s *DocumentService) LogAccess(db *gorm.DB, log *models.DocumentAccessLog) error {
	return db.Create(log).Error
}

// GetAccessLogs retrieves logs for a specific document
func (s *DocumentService) GetAccessLogs(db *gorm.DB, docID uuid.UUID) ([]models.DocumentAccessLog, error) {
	var logs []models.DocumentAccessLog
	if err := db.Model(&models.DocumentAccessLog{}).Where("document_id = ?", docID).Order("created_at desc").Preload("User").Find(&logs).Error; err != nil {
		return nil, err
	}
	return logs, nil
}

