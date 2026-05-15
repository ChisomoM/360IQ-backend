package models

import (
	"time"

	"github.com/google/uuid"
)

// Document represents a document in the UNIDIMS system
type Document struct {
	TenantBaseModel

	// Ownership - which university (tenant) and department
	DepartmentID *uuid.UUID  `json:"department_id" gorm:"type:uuid;index"`
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID"`
	OwnerID      uuid.UUID   `json:"owner_id" gorm:"type:uuid;index;not null"`
	Owner        *User       `json:"owner" gorm:"foreignKey:OwnerID"`

	// Metadata
	Title        string      `json:"title" gorm:"index;not null"`
	Description  string      `json:"description" gorm:"type:text"`
	DocumentType string      `json:"document_type" gorm:"index;not null"` // policy, minutes, report, form, memo
	Category     string      `json:"category" gorm:"index"`               // academic, financial, hr, administrative
	CategoryID   *uuid.UUID  `json:"category_id" gorm:"type:uuid;index"`
	Tags         StringSlice `json:"tags" gorm:"type:jsonb"` // serialized=true

	// Storage
	FilePath string `json:"file_path" gorm:"not null"`
	FileURL  string `json:"file_url"`
	FileName string `json:"file_name" gorm:"not null"`
	FileSize int64  `json:"file_size"`
	FileType string `json:"file_type" gorm:"index"` // pdf, docx, xlsx, png, jpg
	FileHash string `json:"file_hash" gorm:"index"` // SHA256 for integrity

	// Access Control
	VisibilityLevel string `json:"visibility_level" gorm:"default:'department';index"` // public, department, restricted

	// Lifecycle
	Status            string     `json:"status" gorm:"default:'active';index"` // active, archived, deleted, approved, rejected, in_review, changes_requested, signed
	Version           int        `json:"version" gorm:"default:1"`
	ParentDocumentID  *uuid.UUID `json:"parent_document_id" gorm:"type:uuid;index"`
	ParentDocument    *Document  `json:"parent_document,omitempty" gorm:"foreignKey:ParentDocumentID"`
	RetentionPeriod   int        `json:"retention_period"` // Years to retain
	ScheduledDeletion *time.Time `json:"scheduled_deletion"`

	// Modification Tracking
	CreatedByID      uuid.UUID  `json:"created_by_id" gorm:"type:uuid;not null"`
	CreatedBy        *User      `json:"created_by,omitempty" gorm:"foreignKey:CreatedByID"`
	LastModifiedByID *uuid.UUID `json:"last_modified_by_id" gorm:"type:uuid"`
	LastModifiedBy   *User      `json:"last_modified_by,omitempty" gorm:"foreignKey:LastModifiedByID"`

	// Encryption (UNIDIMS Pillar 7)
	IsEncrypted    bool   `json:"is_encrypted" gorm:"default:false;index"`
	EncryptionKey  string `json:"-" gorm:"column:encryption_key"` // Hidden from JSON responses
	EncryptionAlgo string `json:"encryption_algo"`                // AES-256-GCM

	// Audit
	DownloadCount    int        `json:"download_count" gorm:"default:0"`
	ViewCount        int        `json:"view_count" gorm:"default:0"`
	LastAccessedAt   *time.Time `json:"last_accessed_at"`
	LastAccessedByID *uuid.UUID `json:"last_accessed_by_id" gorm:"type:uuid"`

	// Relationships (will be populated when querying with preload)
	Versions            []DocumentVersion    `json:"versions,omitempty" gorm:"foreignKey:DocumentID"`
	AccessLogs          []DocumentAccessLog  `json:"access_logs,omitempty" gorm:"foreignKey:DocumentID"`
	DocumentDepartments []DocumentDepartment `json:"document_departments,omitempty" gorm:"foreignKey:DocumentID"`
}

// DocumentDepartment is the explicit join table for the many-to-many relationship
// between documents and departments. is_primary marks the canonical owning department
// used for analytics attribution. All rows (primary or not) define access-gate scope.
type DocumentDepartment struct {
	TenantBaseModel

	DocumentID   uuid.UUID   `json:"document_id" gorm:"type:uuid;not null;index"`
	DepartmentID uuid.UUID   `json:"department_id" gorm:"type:uuid;not null;index"`
	IsPrimary    bool        `json:"is_primary" gorm:"default:false;index"`
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID"`
}

// DocumentVersion tracks different versions of a document
type DocumentVersion struct {
	TenantBaseModel

	// Reference to parent document
	DocumentID    uuid.UUID `json:"document_id" gorm:"type:uuid;index;not null"`
	Document      *Document `json:"document,omitempty" gorm:"foreignKey:DocumentID"`
	VersionNumber int       `json:"version_number" gorm:"not null"`

	// Storage
	FilePath string `json:"file_path" gorm:"not null"`
	FileURL  string `json:"file_url"`
	FileName string `json:"file_name" gorm:"not null"`
	FileSize int64  `json:"file_size"`
	FileHash string `json:"file_hash"` // SHA256

	// Metadata
	ChangeNotes  string    `json:"change_notes" gorm:"type:text"`
	UploadedByID uuid.UUID `json:"uploaded_by_id" gorm:"type:uuid;not null"`
	UploadedBy   *User     `json:"uploaded_by,omitempty" gorm:"foreignKey:UploadedByID"`

	// Encryption
	IsEncrypted   bool   `json:"is_encrypted" gorm:"default:false"`
	EncryptionKey string `json:"-"`
}

// DocumentAccessLog records all access to documents for audit purposes
type DocumentAccessLog struct {
	TenantBaseModel

	// Reference to document and user
	DocumentID uuid.UUID `json:"document_id" gorm:"type:uuid;index;not null"`
	Document   Document  `json:"document" gorm:"foreignKey:DocumentID"`
	UserID     uuid.UUID `json:"user_id" gorm:"type:uuid;index;not null"`
	User       User      `json:"user" gorm:"foreignKey:UserID"`

	// Action details
	Action    string `json:"action" gorm:"index;not null"` // view, download, edit, delete, share
	IPAddress string `json:"ip_address"`
	UserAgent string `json:"user_agent"`
	Details   string `json:"details" gorm:"type:jsonb"` // Additional metadata as JSON
}

// TableName methods
func (Document) TableName() string {
	return "documents"
}

func (DocumentDepartment) TableName() string {
	return "document_departments"
}

func (DocumentVersion) TableName() string {
	return "document_versions"
}

func (DocumentAccessLog) TableName() string {
	return "document_access_logs"
}
