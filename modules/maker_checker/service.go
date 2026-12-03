package maker_checker

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Actor is the signed-in user a maker-checker call acts for.
type Actor struct {
	TenantID string
	UserID   uuid.UUID
}

const (
	minApprovals = 1
	maxApprovals = 5
)

func checkApprovals(n int) error {
	if n < minApprovals || n > maxApprovals {
		return invalid("required_approvals must be between %d and %d", minApprovals, maxApprovals)
	}
	return nil
}

// checkRole makes sure slug is a role of the tenant, so someone can approve.
func checkRole(db *gorm.DB, tenantID, slug string) error {
	var n int64
	if err := clean(db).Model(&models.Role{}).Where("tenant_id = ? AND slug = ?", tenantID, slug).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return invalid("approver_slug %q is not a role of this organisation", slug)
	}
	return nil
}

// derive fills resource and action from action_code, as reads do through AfterFind.
func derive(r *models.MakerCheckerRule) *models.MakerCheckerRule {
	_ = r.AfterFind(nil)
	return r
}

// ─── Rules ──────────────────────────────────────────────────────────────────

// RuleFilter narrows the rule list.
type RuleFilter struct {
	IsActive   *bool
	ActionCode string
}

// RuleInput is a new rule.
type RuleInput struct {
	Name              string
	ActionCode        string
	RequiredApprovals int
	ApproverSlug      string
	IsActive          *bool // nil means active
}

// RulePatch holds the fields to change; nil fields stay as they are.
type RulePatch struct {
	Name              *string
	ActionCode        *string
	RequiredApprovals *int
	ApproverSlug      *string
	IsActive          *bool
}

func duplicateRule(code string) error {
	return conflict("a maker-checker rule for %s already exists", code)
}

// CreateRule creates a rule in the tenant.
func CreateRule(db *gorm.DB, tenantID string, in RuleInput) (*models.MakerCheckerRule, error) {
	if tenantID == "" {
		return nil, invalid("tenant is required")
	}
	name, code, slug := strings.TrimSpace(in.Name), strings.TrimSpace(in.ActionCode), strings.TrimSpace(in.ApproverSlug)
	if code == "" {
		return nil, invalid("action_code cannot be empty")
	}
	if name == "" {
		return nil, invalid("name cannot be empty")
	}
	if err := checkApprovals(in.RequiredApprovals); err != nil {
		return nil, err
	}
	if slug == "" {
		return nil, invalid("approver_slug cannot be empty")
	}
	if err := checkRole(db, tenantID, slug); err != nil {
		return nil, err
	}
	active := in.IsActive == nil || *in.IsActive
	r := models.MakerCheckerRule{
		TenantID:          tenantID,
		Name:              name,
		ActionCode:        code,
		RequiredApprovals: in.RequiredApprovals,
		ApproverSlug:      slug,
		IsActive:          active,
	}
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&r).Error; err != nil {
			return err
		}
		if !active {
			// is_active has a database default of true, which gorm uses for a
			// false value, so false is written separately
			r.IsActive = false
			return tx.Model(&models.MakerCheckerRule{}).Where("tenant_id = ? AND id = ?", tenantID, r.ID).Update("is_active", false).Error
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, duplicateRule(code)
		}
		return nil, err
	}
	return derive(&r), nil
}

// ListRules returns the tenant's rules, newest first.
func ListRules(db *gorm.DB, tenantID string, f RuleFilter) ([]models.MakerCheckerRule, error) {
	q := clean(db).Where("tenant_id = ?", tenantID)
	if f.IsActive != nil {
		q = q.Where("is_active = ?", *f.IsActive)
	}
	if c := strings.TrimSpace(f.ActionCode); c != "" {
		q = q.Where("action_code = ?", c)
	}
	out := []models.MakerCheckerRule{}
	if err := q.Order("created_at DESC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// GetRule returns one rule of the tenant.
func GetRule(db *gorm.DB, tenantID string, id uuid.UUID) (*models.MakerCheckerRule, error) {
	var r models.MakerCheckerRule
	if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).First(&r).Error; err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// RuleFor returns the tenant's active rule for an action, or nil when the
// action needs no approval.
func RuleFor(db *gorm.DB, tenantID, actionCode string) (*models.MakerCheckerRule, error) {
	var r models.MakerCheckerRule
	err := clean(db).Where("tenant_id = ? AND action_code = ? AND is_active = ?", tenantID, actionCode, true).First(&r).Error
	if notFound(err) == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// UpdateRule changes the fields set in p. The tenant and id never change.
func UpdateRule(db *gorm.DB, tenantID string, id uuid.UUID, p RulePatch) error {
	if _, err := GetRule(db, tenantID, id); err != nil {
		return err
	}
	upd := map[string]interface{}{}
	if p.Name != nil {
		s := strings.TrimSpace(*p.Name)
		if s == "" {
			return invalid("name cannot be empty")
		}
		upd["name"] = s
	}
	if p.ActionCode != nil {
		s := strings.TrimSpace(*p.ActionCode)
		if s == "" {
			return invalid("action_code cannot be empty")
		}
		upd["action_code"] = s
	}
	if p.RequiredApprovals != nil {
		if err := checkApprovals(*p.RequiredApprovals); err != nil {
			return err
		}
		upd["required_approvals"] = *p.RequiredApprovals
	}
	if p.ApproverSlug != nil {
		s := strings.TrimSpace(*p.ApproverSlug)
		if s == "" {
			return invalid("approver_slug cannot be empty")
		}
		if err := checkRole(db, tenantID, s); err != nil {
			return err
		}
		upd["approver_slug"] = s
	}
	if p.IsActive != nil {
		upd["is_active"] = *p.IsActive
	}
	if len(upd) == 0 {
		return nil
	}
	res := clean(db).Model(&models.MakerCheckerRule{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(upd)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			code, _ := upd["action_code"].(string)
			return duplicateRule(code)
		}
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ToggleRule flips is_active on a rule of the tenant and returns the new value.
func ToggleRule(db *gorm.DB, tenantID string, id uuid.UUID) (bool, error) {
	var r models.MakerCheckerRule
	res := clean(db).Model(&r).Clauses(clause.Returning{Columns: []clause.Column{{Name: "is_active"}}}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Update("is_active", gorm.Expr("NOT COALESCE(is_active, false)"))
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		return false, ErrNotFound
	}
	return r.IsActive, nil
}

// DeleteRule soft-deletes a rule of the tenant.
func DeleteRule(db *gorm.DB, tenantID string, id uuid.UUID) error {
	res := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&models.MakerCheckerRule{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── Requests ───────────────────────────────────────────────────────────────

// RequestFilter narrows the request list.
type RequestFilter struct {
	Status     string
	ActionCode string
}

// RequestInput is a new request. The initiator is always the actor.
type RequestInput struct {
	ActionCode   string
	ResourceType string
	ResourceID   *uuid.UUID
	Reason       string
	// RequestData is the payload to run once approved: a JSON value, or a JSON
	// string holding JSON text. Empty means {}.
	RequestData json.RawMessage
}

// requestData turns the request_data field into the JSON text stored in the jsonb column.
func requestData(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", invalid("request_data must be JSON")
		}
		if strings.TrimSpace(s) == "" {
			return "{}", nil
		}
		raw = json.RawMessage(s)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return "", invalid("request_data must be JSON")
	}
	return buf.String(), nil
}

// CreateRequest opens a pending request for an action that has an active rule.
func CreateRequest(db *gorm.DB, a Actor, in RequestInput) (*models.MakerCheckerRequest, error) {
	if a.TenantID == "" {
		return nil, invalid("tenant is required")
	}
	if a.UserID == uuid.Nil {
		return nil, invalid("initiator is required")
	}
	code := strings.TrimSpace(in.ActionCode)
	if code == "" {
		return nil, invalid("action_code cannot be empty")
	}
	rule, err := RuleFor(db, a.TenantID, code)
	if err != nil {
		return nil, err
	}
	if rule == nil {
		return nil, invalid("no active maker-checker rule found for this action")
	}
	data, err := requestData(in.RequestData)
	if err != nil {
		return nil, err
	}
	if in.ResourceID != nil && *in.ResourceID == uuid.Nil {
		in.ResourceID = nil
	}
	r := models.MakerCheckerRequest{
		TenantID:        a.TenantID,
		ActionCode:      code,
		InitiatorUserID: a.UserID,
		ResourceID:      in.ResourceID,
		ResourceType:    strings.TrimSpace(in.ResourceType),
		Status:          models.MCRequestPending,
		Reason:          strings.TrimSpace(in.Reason),
		RequestData:     data,
	}
	if err := clean(db).Create(&r).Error; err != nil {
		return nil, err
	}
	_ = r.AfterFind(nil)
	return &r, nil
}

func preloadApprovals(tenantID string) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.Where("tenant_id = ?", tenantID).Order("created_at ASC")
	}
}

// ListRequests returns the tenant's requests with their approvals, newest first.
func ListRequests(db *gorm.DB, tenantID string, f RequestFilter) ([]models.MakerCheckerRequest, error) {
	q := clean(db).Preload("Approvals", preloadApprovals(tenantID)).Where("tenant_id = ?", tenantID)
	if s := strings.TrimSpace(f.Status); s != "" {
		q = q.Where("status = ?", s)
	}
	if c := strings.TrimSpace(f.ActionCode); c != "" {
		q = q.Where("action_code = ?", c)
	}
	out := []models.MakerCheckerRequest{}
	if err := q.Order("created_at DESC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// GetRequest returns one request of the tenant with its approvals.
func GetRequest(db *gorm.DB, tenantID string, id uuid.UUID) (*models.MakerCheckerRequest, error) {
	var r models.MakerCheckerRequest
	if err := clean(db).Preload("Approvals", preloadApprovals(tenantID)).
		Where("tenant_id = ? AND id = ?", tenantID, id).First(&r).Error; err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// lockRequest loads a request of the tenant and holds its row until tx ends, so
// decisions on one request happen one at a time.
func lockRequest(tx *gorm.DB, tenantID string, id uuid.UUID) (*models.MakerCheckerRequest, error) {
	var r models.MakerCheckerRequest
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND id = ?", tenantID, id).First(&r).Error; err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// checkDecider refuses a decision the actor may not make on a pending request:
// their own request, a role other than the rule's approver, or a second answer.
// It returns the rule that governs the request.
func checkDecider(tx *gorm.DB, a Actor, r *models.MakerCheckerRequest, verb string) (*models.MakerCheckerRule, error) {
	if r.Status != models.MCRequestPending {
		return nil, invalid("request is not pending approval")
	}
	if r.InitiatorUserID == a.UserID {
		return nil, forbidden("initiator cannot %s their own request", verb)
	}
	// the rule may have been switched off since the request was made; it still
	// decides who approves and how many approvals the request needs
	var rule models.MakerCheckerRule
	if err := tx.Where("tenant_id = ? AND action_code = ?", a.TenantID, r.ActionCode).First(&rule).Error; err != nil {
		if notFound(err) == ErrNotFound {
			return nil, invalid("no maker-checker rule found for this action")
		}
		return nil, err
	}
	var u models.User
	if err := tx.Select("id", "role_slug").Where("tenant_id = ? AND id = ?", a.TenantID, a.UserID).First(&u).Error; err != nil {
		if notFound(err) == ErrNotFound {
			return nil, forbidden("only the %s role can %s this request", rule.ApproverSlug, verb)
		}
		return nil, err
	}
	if u.RoleSlug != rule.ApproverSlug {
		return nil, forbidden("only the %s role can %s this request", rule.ApproverSlug, verb)
	}
	var n int64
	if err := tx.Model(&models.MakerCheckerApproval{}).
		Where("tenant_id = ? AND request_id = ? AND approver_user_id = ?", a.TenantID, r.ID, a.UserID).
		Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, conflict("you have already responded to this request")
	}
	return &rule, nil
}

func record(tx *gorm.DB, a Actor, requestID uuid.UUID, approved bool, comment string) error {
	ap := models.MakerCheckerApproval{
		TenantID:       a.TenantID,
		RequestID:      requestID,
		ApproverUserID: a.UserID,
		Approved:       approved,
		Comment:        strings.TrimSpace(comment),
	}
	if err := tx.Create(&ap).Error; err != nil {
		if isUniqueViolation(err) {
			return conflict("you have already responded to this request")
		}
		return err
	}
	return nil
}

// ApproveRequest records the actor's approval of a pending request. The request
// becomes approved, once, when its approvals reach the rule's required count.
// It returns the request's status after the approval.
func ApproveRequest(db *gorm.DB, a Actor, id uuid.UUID, comment string) (models.MakerCheckerRequestStatus, error) {
	var status models.MakerCheckerRequestStatus
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		r, err := lockRequest(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		rule, err := checkDecider(tx, a, r, "approve")
		if err != nil {
			return err
		}
		if err := record(tx, a, r.ID, true, comment); err != nil {
			return err
		}
		var approvals int64
		if err := tx.Model(&models.MakerCheckerApproval{}).
			Where("tenant_id = ? AND request_id = ? AND approved = ?", a.TenantID, r.ID, true).
			Count(&approvals).Error; err != nil {
			return err
		}
		status = models.MCRequestPending
		if approvals >= int64(rule.RequiredApprovals) {
			status = models.MCRequestApproved
			return tx.Model(&models.MakerCheckerRequest{}).
				Where("tenant_id = ? AND id = ? AND status = ?", a.TenantID, r.ID, models.MCRequestPending).
				Update("status", status).Error
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return status, nil
}

// RejectRequest records the actor's rejection and closes the request.
func RejectRequest(db *gorm.DB, a Actor, id uuid.UUID, comment string) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		r, err := lockRequest(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if _, err := checkDecider(tx, a, r, "reject"); err != nil {
			return err
		}
		if err := record(tx, a, r.ID, false, comment); err != nil {
			return err
		}
		return tx.Model(&models.MakerCheckerRequest{}).
			Where("tenant_id = ? AND id = ?", a.TenantID, r.ID).
			Update("status", models.MCRequestRejected).Error
	})
}

// ExecuteRequest marks an approved request of the tenant as executed.
func ExecuteRequest(db *gorm.DB, tenantID string, id uuid.UUID) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		r, err := lockRequest(tx, tenantID, id)
		if err != nil {
			return err
		}
		if r.Status != models.MCRequestApproved {
			return invalid("Request must be approved before execution")
		}
		return tx.Model(&models.MakerCheckerRequest{}).
			Where("tenant_id = ? AND id = ?", tenantID, r.ID).
			Updates(map[string]interface{}{"status": models.MCRequestExecuted, "executed_at": time.Now()}).Error
	})
}
