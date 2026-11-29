// Package proposals is the shared review lifecycle for everything AI proposes.
// The AI proposes and states its confidence, code validates, a person edits,
// approves or denies. Only approval has an effect, through the ApprovalHook
// registered for the proposal type.
//
// Confidence is advisory metadata for the reviewer. It is never an input to
// client scoring, valuation, tiers or any automatic decision.
//
// Ownership (Wave 2): proposals.go is the contract and changes only through the
// lead. Everything else in this package (service, validation, handlers,
// migrate.go, tests) belongs to Q3.
package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Status values.
const (
	StatusProposed   = "PROPOSED"
	StatusApproved   = "APPROVED"
	StatusDenied     = "DENIED"     // returned by Deny; the row itself is deleted
	StatusSuperseded = "SUPERSEDED" // replaced by a newer proposal with the same fingerprint
)

// Evidence kinds.
const (
	EvidenceWeb      = "WEB"
	EvidenceDocument = "DOCUMENT"
	EvidenceProfile  = "PROFILE"
)

// Evidence is one source backing a proposal. The same shape is used for
// agent step sources (models.AgentStep.Sources).
type Evidence struct {
	Kind        string     `json:"kind"`
	URL         string     `json:"url,omitempty"`
	Title       string     `json:"title,omitempty"`
	Publisher   string     `json:"publisher,omitempty"`
	DocumentID  *uuid.UUID `json:"document_id,omitempty"`
	Version     int        `json:"version,omitempty"`
	Page        int        `json:"page,omitempty"`
	Field       string     `json:"field,omitempty"` // profile field, for PROFILE evidence
	Quote       string     `json:"quote,omitempty"` // must be found in the source text
	PublishedAt *time.Time `json:"published_at,omitempty"`
	RetrievedAt *time.Time `json:"retrieved_at,omitempty"`
	StepID      *uuid.UUID `json:"step_id,omitempty"` // agent step that found it
}

// Confidence bands shown in the UI (a word and an icon, never colour alone).
const (
	BandLow    = "LOW"
	BandMedium = "MEDIUM"
	BandHigh   = "HIGH"
)

// Band maps a confidence to its display band.
func Band(confidence float64) string {
	switch {
	case confidence >= 0.75:
		return BandHigh
	case confidence >= 0.4:
		return BandMedium
	default:
		return BandLow
	}
}

// NewProposal is what an AI feature submits.
type NewProposal struct {
	Type             string
	Feature          string
	RunID            *uuid.UUID
	SubjectKind      string
	SubjectID        *uuid.UUID
	Fingerprint      string // stable identity of the claim, built by the feature
	Summary          string
	Content          json.RawMessage
	Confidence       float64
	ConfidenceReason string
	Evidence         []Evidence
	Model            string
}

// ApprovalHook applies an approved proposal. One hook per proposal type.
type ApprovalHook interface {
	Type() string
	// Validate checks type-specific content (AI or edited) before it is stored or applied.
	Validate(content json.RawMessage) error
	// Apply runs inside the approval transaction. final is the edited content
	// if the reviewer edited it, else the AI's content.
	Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error
	// Permission is the permission code needed to approve or deny this type.
	Permission() string
}

// ViewAudited is an optional ApprovalHook behaviour for sensitive claims. When
// AuditViews reports true, every time a proposal of that type is returned to a
// person by List or Get, an audit row records who saw it.
type ViewAudited interface {
	AuditViews() bool
}

// SourceText returns the stored text of a source so code can check that a
// quote really appears in it. Web text comes from agent steps, document text
// from docknow, profile text from profiles.
type SourceText interface {
	Text(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error)
}

// Errors.
var (
	ErrNotFound   = errors.New("proposal not found")
	ErrNotPending = errors.New("proposal is no longer waiting for review")
	ErrInvalid    = errors.New("proposal is not valid")
	ErrSuppressed = errors.New("this exact proposal was already approved")
	ErrNoHook     = errors.New("no approval hook is registered for this proposal type")
	ErrForbidden  = errors.New("you do not have permission to review this proposal")
)

// Service is the proposal lifecycle. Method bodies belong to Q3.
type Service struct {
	Hooks   map[string]ApprovalHook
	Sources []SourceText
	Now     func() time.Time
	// HasPermission checks a user's permission code (wired by the lead to rbac).
	HasPermission func(db *gorm.DB, userID uuid.UUID, code string) (bool, error)
}

// RegisterHook adds the hook for its type.
func (s *Service) RegisterHook(h ApprovalHook) {
	if s.Hooks == nil {
		s.Hooks = map[string]ApprovalHook{}
	}
	s.Hooks[h.Type()] = h
}

// Create validates and stores a proposal. Duplicates (same fingerprint and
// still PROPOSED) merge evidence into the existing one. An exact repeat of an
// approved proposal (fingerprint, subject and content) returns ErrSuppressed.
func (s *Service) Create(ctx context.Context, db *gorm.DB, tenantID string, in NewProposal) (*models.Proposal, error) {
	return s.create(ctx, db, tenantID, in)
}

// SaveEdit stores the reviewer's edited version without deciding.
func (s *Service) SaveEdit(db *gorm.DB, actor profiles.Actor, id uuid.UUID, edited json.RawMessage) error {
	return s.saveEdit(db, actor, id, edited)
}

// Approve applies the proposal through its hook and marks it APPROVED.
func (s *Service) Approve(db *gorm.DB, actor profiles.Actor, id uuid.UUID, edited json.RawMessage, reason string) (*models.Proposal, error) {
	return s.approve(db, actor, id, edited, reason)
}

// Deny deletes the proposal for good and writes an audit row. It returns the
// proposal as it was, marked DENIED. Nothing blocks the claim being proposed
// again. The reason is optional and is not kept after the deletion.
func (s *Service) Deny(db *gorm.DB, actor profiles.Actor, id uuid.UUID, reason string) (*models.Proposal, error) {
	return s.deny(db, actor, id, reason)
}

// ListFilter selects proposals for the review inbox.
type ListFilter struct {
	Status      string
	Type        string
	Feature     string
	SubjectKind string
	SubjectID   *uuid.UUID
	RunID       *uuid.UUID
	Limit       int
	Offset      int
}

// List returns proposals the actor may review.
func (s *Service) List(db *gorm.DB, actor profiles.Actor, f ListFilter) ([]models.Proposal, int64, error) {
	return s.list(db, actor, f)
}

// Get returns one proposal the actor may review.
func (s *Service) Get(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*models.Proposal, error) {
	return s.get(db, actor, id)
}
