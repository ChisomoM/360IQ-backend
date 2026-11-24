package profiles

import (
	"fmt"
	"time"

	"backend/models"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DocumentDTO is a document linked to a company.
type DocumentDTO struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	DocumentType string    `json:"document_type"`
	FileName     string    `json:"file_name"`
	FileType     string    `json:"file_type"`
	FileSize     int64     `json:"file_size"`
	Status       string    `json:"status"`
	LinkedAt     time.Time `json:"linked_at"`
}

func requireUser(actor Actor) error {
	if actor.User == nil {
		return fmt.Errorf("%w: a user is required to check document access", ErrInvalid)
	}
	return nil
}

// ListCompanyDocuments returns the documents linked to a company that the actor
// is allowed to open under the existing document access rules (documents.view_all,
// department scope, visibility level, ownership). Documents the actor cannot
// open are omitted without being counted.
func ListCompanyDocuments(db *gorm.DB, actor Actor, companyID uuid.UUID) ([]DocumentDTO, error) {
	if err := requireUser(actor); err != nil {
		return nil, err
	}
	if _, err := loadAccount(db, actor.TenantID, companyID, false); err != nil {
		return nil, err
	}
	var links []models.CompanyDocument
	if err := clean(db).Where("tenant_id = ? AND account_id = ?", actor.TenantID, companyID).Order("created_at DESC").Limit(500).Find(&links).Error; err != nil {
		return nil, err
	}
	out := []DocumentDTO{}
	for _, l := range links {
		var doc models.Document
		if err := clean(db).Where("tenant_id = ? AND id = ?", actor.TenantID, l.DocumentID).First(&doc).Error; err != nil {
			continue
		}
		if !services.CanAccessDocument(clean(db), actor.User, &doc) {
			continue
		}
		out = append(out, DocumentDTO{
			ID: doc.ID.String(), Title: doc.Title, DocumentType: doc.DocumentType, FileName: doc.FileName,
			FileType: doc.FileType, FileSize: doc.FileSize, Status: doc.Status, LinkedAt: l.CreatedAt,
		})
	}
	return out, nil
}

// LinkDocument links an existing document to a company. The actor must be able
// to open the document; otherwise it is reported as not found.
func LinkDocument(db *gorm.DB, actor Actor, companyID, documentID uuid.UUID) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	return inTx(db, actor.TenantID, "", func(tx *gorm.DB) error {
		if _, err := loadAccount(tx, actor.TenantID, companyID, true); err != nil {
			return err
		}
		var doc models.Document
		if err := clean(tx).Where("tenant_id = ? AND id = ?", actor.TenantID, documentID).First(&doc).Error; err != nil ||
			!services.CanAccessDocument(clean(tx), actor.User, &doc) {
			return fmt.Errorf("%w: document not found", ErrNotFound)
		}
		var n int64
		clean(tx).Model(&models.CompanyDocument{}).Where("tenant_id = ? AND account_id = ? AND document_id = ?", actor.TenantID, companyID, documentID).Count(&n)
		if n > 0 {
			return nil // already linked
		}
		u := actor.UserID
		row := models.CompanyDocument{TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID}, AccountID: companyID, DocumentID: documentID, LinkedBy: &u}
		if err := clean(tx).Create(&row).Error; err != nil {
			return err
		}
		return audit(tx, actor, "PROFILE_DOCUMENT_LINK", "profiles", companyID, map[string]interface{}{"document_id": documentID.String()})
	})
}

// UnlinkDocument removes the link between a company and a document.
func UnlinkDocument(db *gorm.DB, actor Actor, companyID, documentID uuid.UUID) error {
	return inTx(db, actor.TenantID, "", func(tx *gorm.DB) error {
		if _, err := loadAccount(tx, actor.TenantID, companyID, true); err != nil {
			return err
		}
		res := clean(tx).Where("tenant_id = ? AND account_id = ? AND document_id = ?", actor.TenantID, companyID, documentID).Delete(&models.CompanyDocument{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: document is not linked to this company", ErrNotFound)
		}
		return audit(tx, actor, "PROFILE_DOCUMENT_UNLINK", "profiles", companyID, map[string]interface{}{"document_id": documentID.String()})
	})
}
