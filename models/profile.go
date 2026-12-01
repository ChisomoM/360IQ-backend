package models

import (
	"time"

	"github.com/google/uuid"
)

// PersonCompanyLink ties a person (Contact) to a company (Account) for a period.
// A person may have several active links at once. A job change ends one link and
// starts another; ended links stay so both companies keep the connection.
type PersonCompanyLink struct {
	TenantBaseModel
	ContactID  uuid.UUID  `json:"contact_id" gorm:"type:uuid;not null;index"`
	AccountID  uuid.UUID  `json:"account_id" gorm:"type:uuid;not null;index"`
	Title      string     `json:"title"`
	Department string     `json:"department"`
	StartDate  *time.Time `json:"start_date" gorm:"type:date"`
	EndDate    *time.Time `json:"end_date" gorm:"type:date"`
	IsPrimary  bool       `json:"is_primary" gorm:"default:false"`
	CreatedBy  *uuid.UUID `json:"created_by" gorm:"type:uuid"`
}

// ProfileFieldValue records where a value of a person/company field came from.
// IsCurrent marks the value presently applied to the entity column.
type ProfileFieldValue struct {
	TenantBaseModel
	EntityType string     `json:"entity_type" gorm:"not null;index:idx_pfv_entity,priority:1"` // PERSON | COMPANY
	EntityID   uuid.UUID  `json:"entity_id" gorm:"type:uuid;not null;index:idx_pfv_entity,priority:2"`
	Field      string     `json:"field" gorm:"not null;index:idx_pfv_entity,priority:3"`
	Value      string     `json:"value" gorm:"type:text"`
	SourceType string     `json:"source_type" gorm:"not null"` // FORM | CARD | VOICE | NOTE | RESEARCH | MANUAL | IMPORT
	SourceRef  string     `json:"source_ref"`                  // id of the capture/document that produced it
	Status     string     `json:"status" gorm:"not null"`      // CONFIRMED | AI_SUGGESTED
	Confidence float64    `json:"confidence"`                  // 0..1
	AddedBy    *uuid.UUID `json:"added_by" gorm:"type:uuid"`
	IsCurrent  bool       `json:"is_current" gorm:"default:false;index"`
}

// ProfileInteraction is one timeline entry on a person and/or company.
type ProfileInteraction struct {
	TenantBaseModel
	ContactID  *uuid.UUID `json:"contact_id" gorm:"type:uuid;index"`
	AccountID  *uuid.UUID `json:"account_id" gorm:"type:uuid;index"`
	Kind       string     `json:"kind" gorm:"not null"` // NOTE | CALL | MEETING | EMAIL | LEAD_FORM | CARD_SCAN | VOICE_NOTE | JOB_CHANGE | MERGE | SYSTEM
	Summary    string     `json:"summary" gorm:"type:text"`
	SourceType string     `json:"source_type"`
	SourceRef  string     `json:"source_ref"`
	OccurredAt time.Time  `json:"occurred_at" gorm:"index"`
	CreatedBy  *uuid.UUID `json:"created_by" gorm:"type:uuid"`
	DealID     *uuid.UUID `json:"deal_id" gorm:"type:uuid;index"` // set when the entry belongs to a deal's timeline
}

// CompanyDocument is a light join between a company and an existing document.
type CompanyDocument struct {
	TenantBaseModel
	AccountID  uuid.UUID  `json:"account_id" gorm:"type:uuid;not null;index"`
	DocumentID uuid.UUID  `json:"document_id" gorm:"type:uuid;not null;index"`
	LinkedBy   *uuid.UUID `json:"linked_by" gorm:"type:uuid"`
}

// ProfileMerge stores a merge and the snapshot needed to undo it.
type ProfileMerge struct {
	TenantBaseModel
	EntityType string     `json:"entity_type" gorm:"not null;index"` // PERSON | COMPANY
	SurvivorID uuid.UUID  `json:"survivor_id" gorm:"type:uuid;not null;index"`
	MergedID   uuid.UUID  `json:"merged_id" gorm:"type:uuid;not null;index"`
	Status     string     `json:"status" gorm:"not null;default:'MERGED'"` // MERGED | UNDONE
	Snapshot   string     `json:"snapshot" gorm:"type:text"`               // JSON, see modules/profiles/merge.go
	MergedAt   time.Time  `json:"merged_at"`
	MergedBy   uuid.UUID  `json:"merged_by" gorm:"type:uuid"`
	UndoneAt   *time.Time `json:"undone_at"`
	UndoneBy   *uuid.UUID `json:"undone_by" gorm:"type:uuid"`
}

// PossibleDuplicate is a pair of records that share a contact detail, queued for someone allowed to see
// contact details. It exists because a user who may not see those details cannot be told about the match.
type PossibleDuplicate struct {
	TenantBaseModel
	EntityType string     `json:"entity_type" gorm:"not null;index"`         // PERSON | COMPANY
	RecordID   uuid.UUID  `json:"record_id" gorm:"type:uuid;not null;index"` // the record just created
	OtherID    uuid.UUID  `json:"other_id" gorm:"type:uuid;not null"`        // the existing record it resembles
	Reason     string     `json:"reason" gorm:"not null"`                    // EMAIL | PHONE | DOMAIN
	Status     string     `json:"status" gorm:"not null;default:OPEN;index"`
	CreatedBy  uuid.UUID  `json:"created_by" gorm:"type:uuid"`
	ResolvedBy *uuid.UUID `json:"resolved_by" gorm:"type:uuid"`
	ResolvedAt *time.Time `json:"resolved_at"`
	Resolution string     `json:"resolution"` // MERGED | DISMISSED
}
