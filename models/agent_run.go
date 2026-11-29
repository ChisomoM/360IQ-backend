package models

import (
	"time"

	"github.com/google/uuid"
)

// AgentRun is one execution of an agent definition (modules/agents). Runs are
// processed in the background by River workers. Ownership: Q1 (Wave 2) may add
// fields and indexes; renaming or removing fields goes through the lead.
type AgentRun struct {
	TenantBaseModel
	Agent       string     `json:"agent" gorm:"not null;index"`   // definition name, e.g. "research.company"
	Feature     string     `json:"feature" gorm:"not null;index"` // ledger feature
	Status      string     `json:"status" gorm:"not null;index"`  // see agents.RunStatus
	StartedBy   uuid.UUID  `json:"started_by" gorm:"type:uuid;not null;index"`
	SubjectKind string     `json:"subject_kind" gorm:"index"` // ACCOUNT | CONTACT | DOCUMENT | ""
	SubjectID   *uuid.UUID `json:"subject_id" gorm:"type:uuid;index"`
	Reason      string     `json:"reason"`             // why the run happened (audit and privacy), e.g. "company created"
	Input       string     `json:"-" gorm:"type:text"` // JSON input for the definition
	Model       string     `json:"model"`              // pinned for the whole run
	Attempt     int        `json:"attempt"`
	StopReason  string     `json:"stop_reason"` // done | budget_turns | budget_cost | ... | cancelled | error code
	ErrorKind   string     `json:"error_kind"`
	Spent       string     `json:"spent" gorm:"type:jsonb;default:'{}'"`  // JSON agents.Spent
	Budget      string     `json:"budget" gorm:"type:jsonb;default:'{}'"` // JSON agents.Budget
	CostMicro   int64      `json:"cost_micro_usd"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	CancelledBy *uuid.UUID `json:"cancelled_by" gorm:"type:uuid"`
	// HeartbeatAt is set by the runner after every step; the reaper uses it to find stuck RUNNING runs.
	HeartbeatAt *time.Time `json:"heartbeat_at" gorm:"index"`
	// NextAttemptAt is set with WAITING: the earliest time the run may resume.
	NextAttemptAt *time.Time `json:"next_attempt_at"`
	// Crashes counts the times the run was found stuck (its worker died or hung).
	// It is separate from Attempt, which also grows on every resume after a wait.
	Crashes int `json:"crashes" gorm:"not null;default:0"`
}

// AgentStep is one persisted step of a run: a model turn or a tool call. Steps
// are the "how this was found" record and the resume point.
type AgentStep struct {
	TenantBaseModel
	RunID     uuid.UUID `json:"run_id" gorm:"type:uuid;not null;index:ix_agent_steps_run_seq,priority:1"`
	Seq       int       `json:"seq" gorm:"not null;index:ix_agent_steps_run_seq,priority:2"`
	Kind      string    `json:"kind" gorm:"not null"`                   // MODEL | TOOL | SERVER_TOOL | NOTE
	Name      string    `json:"name"`                                   // tool name, or model id for MODEL steps
	Request   string    `json:"-" gorm:"type:text"`                     // JSON; personal data, subject to retention
	Response  string    `json:"-" gorm:"type:text"`                     // JSON; personal data, subject to retention
	Sources   string    `json:"sources" gorm:"type:jsonb;default:'[]'"` // JSON []proposals.Evidence found in this step
	Summary   string    `json:"summary"`                                // one line for the run log view, no personal data beyond names
	IsError   bool      `json:"is_error"`
	CostMicro int64     `json:"cost_micro_usd"`
	At        time.Time `json:"at"`
}

func (AgentRun) TableName() string  { return "agent_runs" }
func (AgentStep) TableName() string { return "agent_steps" }
