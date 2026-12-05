package esign

import (
	"fmt"
	"io"

	"backend/models"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// UploadFiles stores and reads files through the existing upload service, in
// the tenant's bucket, where the document flow keeps them.
type UploadFiles struct{ Upload *services.UploadService }

const maxFileBytes = 50 << 20

func (f UploadFiles) Read(tenantID, path string) ([]byte, error) {
	obj, err := f.Upload.GetFile(tenantID, path)
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("file larger than 50 MB")
	}
	return data, nil
}

func (f UploadFiles) Write(tenantID, path string, data []byte, contentType string) error {
	return f.Upload.PutBytes(tenantID, path, data, contentType)
}

// EmailMailer sends through the existing email service.
type EmailMailer struct{ Email *services.EmailService }

func (m EmailMailer) Send(mail Mail) error {
	var atts []services.EmailAttachment
	for _, a := range mail.Attachments {
		atts = append(atts, services.EmailAttachment{Name: a.Name, ContentType: a.ContentType, Data: a.Data})
	}
	return m.Email.SendHTMLEmailWithAttachments(mail.To, mail.Subject, mail.HTML, atts)
}

// DocumentVersions stores versions through the existing document service.
type DocumentVersions struct{ Docs *services.DocumentService }

func (v DocumentVersions) CreateVersion(db *gorm.DB, docID uuid.UUID, ver *models.DocumentVersion) error {
	return v.Docs.CreateVersion(db, docID, ver)
}
