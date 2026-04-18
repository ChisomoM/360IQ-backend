package models

// TenantBaseModel extends BaseModel with a tenant_id column.
// Embed this instead of BaseModel in all tenant-scoped models.
type TenantBaseModel struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"index;not null"`
}