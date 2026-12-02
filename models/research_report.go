package models

import (
	"time"

	"github.com/google/uuid"
)

// ResearchReport is one research request on a company (modules/research). It
// is made of sections, each an agent run. Status is derived from the runs and
// stored here once it is final, so a finished report is cheap to read.
// Ownership: Wave 4b, B1.
type ResearchReport struct {
	TenantBaseModel
	CompanyID   uuid.UUID  `json:"company_id" gorm:"type:uuid;not null;index"`
	Status      string     `json:"status" gorm:"not null;index"` // RUNNING | SUCCEEDED | REDUCED | FAILED | CANCELLED
	Trigger     string     `json:"trigger" gorm:"not null"`      // MANUAL | COMPANY_CREATED | CAPTURE
	Reason      string     `json:"reason"`
	Focus       string     `json:"focus"`
	StartedBy   uuid.UUID  `json:"started_by" gorm:"type:uuid;not null"`
	CapMicroUSD int64      `json:"cap_micro_usd"` // most the whole report may spend
	PEP         bool       `json:"pep"`           // the starter may review PEP matches, so PEP screening is part of it
	Sensitive   bool       `json:"sensitive"`     // the brief reads notes, needs and history
	CancelledBy *uuid.UUID `json:"cancelled_by" gorm:"type:uuid"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// ResearchSection is one section of a report. RunID is nil until its run is
// started (the brief starts last). Status and Message are set only for a
// section that has no run (skipped, or could not be started); otherwise the
// run's status counts.
type ResearchSection struct {
	TenantBaseModel
	ReportID    uuid.UUID  `json:"report_id" gorm:"type:uuid;not null;uniqueIndex:ux_research_sections_report_key,priority:1"`
	Key         string     `json:"key" gorm:"not null;uniqueIndex:ux_research_sections_report_key,priority:2"`
	RunID       *uuid.UUID `json:"run_id" gorm:"type:uuid;index"`
	CapMicroUSD int64      `json:"cap_micro_usd"`
	Status      string     `json:"status"`  // "" | SKIPPED | FAILED | CANCELLED (only without a run)
	Message     string     `json:"message"` // why it was skipped or not started
	Summary     string     `json:"summary" gorm:"type:text"`
}

// ResearchFinding is one fact a section found, with its sources.
type ResearchFinding struct {
	TenantBaseModel
	ReportID   uuid.UUID  `json:"report_id" gorm:"type:uuid;not null;index"`
	RunID      uuid.UUID  `json:"run_id" gorm:"type:uuid;not null;index"`
	CompanyID  uuid.UUID  `json:"company_id" gorm:"type:uuid;not null"`
	Section    string     `json:"section" gorm:"not null"`
	Title      string     `json:"title"`
	Detail     string     `json:"detail" gorm:"type:text"`
	OccurredOn *time.Time `json:"occurred_on" gorm:"type:date"`
	Tone       string     `json:"tone" gorm:"not null"` // POSITIVE | NEGATIVE | NEUTRAL
	Verified   bool       `json:"verified"`
	Evidence   string     `json:"evidence" gorm:"type:jsonb;default:'[]'"` // JSON []proposals.Evidence
	TitleKey   string     `json:"-" gorm:"index"`                          // normalised title, to refuse repeats in one report
}

// ResearchBrief is the "For you" section of a report.
type ResearchBrief struct {
	TenantBaseModel
	ReportID    uuid.UUID `json:"report_id" gorm:"type:uuid;not null;uniqueIndex"`
	RunID       uuid.UUID `json:"run_id" gorm:"type:uuid;not null"`
	Overview    string    `json:"overview" gorm:"type:text"`
	Fit         string    `json:"fit" gorm:"type:text"`
	Connections string    `json:"connections" gorm:"type:text"`
	Opening     string    `json:"opening" gorm:"type:text"`
	NextSteps   string    `json:"next_steps" gorm:"type:jsonb;default:'[]'"` // JSON []string
	Assumptions string    `json:"assumptions" gorm:"type:text"`
	Sensitive   bool      `json:"sensitive"` // made with notes, needs and history
}

// ResearchSettings is an organisation's research settings.
type ResearchSettings struct {
	BaseModel
	TenantID  string     `json:"tenant_id" gorm:"uniqueIndex;not null"`
	About     string     `json:"about" gorm:"type:text"` // "About your business"
	UpdatedBy *uuid.UUID `json:"updated_by" gorm:"type:uuid"`
}

func (ResearchReport) TableName() string   { return "research_reports" }
func (ResearchSection) TableName() string  { return "research_sections" }
func (ResearchFinding) TableName() string  { return "research_findings" }
func (ResearchBrief) TableName() string    { return "research_briefs" }
func (ResearchSettings) TableName() string { return "research_settings" }
