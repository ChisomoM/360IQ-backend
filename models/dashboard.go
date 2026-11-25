package models

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// DashboardCardDefinition represents a card template that can be shown on dashboards
// Visibility is controlled by user permissions, not department/role rules
type DashboardCardDefinition struct {
	BaseModel
	TenantID            string `json:"tenant_id" gorm:"uniqueIndex:idx_dashboard_cards_tenant_card;not null"`
	CardID              string `json:"card_id" gorm:"uniqueIndex:idx_dashboard_cards_tenant_card;not null"`
	Title               string `json:"title" gorm:"not null"`
	Description         string `json:"description"`
	CardType            string `json:"card_type" gorm:"not null"`                            // "escalations", "chart", "metric", "table"
	LayoutZone          string `json:"layout_zone" gorm:"type:varchar(20);default:'middle'"` // "top", "side", "middle"
	OrderIndex          int    `json:"order_index" gorm:"default:0"`
	Config              string `json:"config" gorm:"type:jsonb"`                            // Card-specific settings (e.g., { "threshold_days": 7 })
	RequiredPermissions string `json:"required_permissions" gorm:"type:jsonb;default:'[]'"` // JSON array of permission codes required to view this card
	Enabled             bool   `json:"enabled" gorm:"default:true"`                         // Admin can temporarily disable a card
}

// TableName specifies the table name for DashboardCardDefinition
func (DashboardCardDefinition) TableName() string {
	return "dashboard_card_definitions"
}

// EscalationItem represents a document/approval that's overdue
type EscalationItem struct {
	DocumentID        uuid.UUID `json:"document_id"`
	DocumentTitle     string    `json:"document_title"`
	DocumentType      string    `json:"document_type"`
	DepartmentID      uuid.UUID `json:"department_id"`
	DepartmentName    string    `json:"department_name"`
	CurrentStage      string    `json:"current_stage"` // workflow step name
	CurrentApproverID uuid.UUID `json:"current_approver_id"`
	ApproverName      string    `json:"approver_name"`
	DaysPending       int       `json:"days_pending"`
	Status            string    `json:"status"` // "pending", "urgent", "critical"
	CreatedAt         time.Time `json:"created_at"`
	DocumentCreatedAt time.Time `json:"document_created_at"`
}

// DashboardCardResponse is sent to frontend
type DashboardCardResponse struct {
	CardID     string          `json:"card_id"`
	Title      string          `json:"title"`
	CardType   string          `json:"card_type"`
	LayoutZone string          `json:"layout_zone"`
	OrderIndex int             `json:"order_index"`
	Data       interface{}     `json:"data"` // Type depends on card_type
	Config     json.RawMessage `json:"config"`
}

// DashboardCardsGroupedByZone groups cards by their layout zones
type DashboardCardsGroupedByZone struct {
	Top    []DashboardCardResponse `json:"top"`
	Side   []DashboardCardResponse `json:"side"`
	Middle []DashboardCardResponse `json:"middle"`
}

// UpdateCardDefinitionRequest is the new request payload for updating card definition (permission-based)
type UpdateCardDefinitionRequest struct {
	Title               string                 `json:"title" binding:"required"`
	Description         string                 `json:"description"`
	RequiredPermissions []string               `json:"required_permissions"` // List of permission codes required to view
	LayoutZone          string                 `json:"layout_zone"`          // "top", "side", "middle"
	OrderIndex          int                    `json:"order_index"`
	Enabled             bool                   `json:"enabled"`
	Config              map[string]interface{} `json:"config"`
}

// CreateCardDefinitionRequest is the request payload for creating a new card definition
type CreateCardDefinitionRequest struct {
	Title               string                 `json:"title" binding:"required"`
	Description         string                 `json:"description"`
	CardType            string                 `json:"card_type" binding:"required"`   // "metric", "chart", "table", "escalations"
	LayoutZone          string                 `json:"layout_zone" binding:"required"` // "top", "side", "middle"
	OrderIndex          int                    `json:"order_index"`
	RequiredPermissions []string               `json:"required_permissions"` // Permission codes needed to view this card
	Config              map[string]interface{} `json:"config"`
}

// Scan implements the sql.Scanner interface for EscalationItem
func (e *EscalationItem) Scan(value interface{}) error {
	bytes, ok := value.([]byte)
	if !ok {
		return error(nil)
	}
	return json.Unmarshal(bytes, &e)
}

// Value implements the driver.Valuer interface for EscalationItem
func (e EscalationItem) Value() (driver.Value, error) {
	return json.Marshal(e)
}
