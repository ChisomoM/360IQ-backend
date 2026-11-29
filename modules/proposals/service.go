package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// clean returns a session without clauses carried over from a tenant-scoped
// request session. Every query below names its tenant explicitly.
func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) retention() time.Duration {
	if s.DeniedRetention > 0 {
		return s.DeniedRetention
	}
	return DefaultDeniedRetention
}

// advisoryNamespace keeps the proposal locks apart from other advisory locks.
const advisoryNamespace = 7341

// lockFingerprint serialises Create calls for one claim, so two agents
// proposing the same thing at once end up with one proposal.
func lockFingerprint(tx *gorm.DB, tenantID, typ, fingerprint string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?, hashtext(?))", advisoryNamespace, tenantID+"|"+typ+"|"+fingerprint).Error
}

// sourceText asks each registered source in turn; the first that has the
// text wins.
func (s *Service) sourceText(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error) {
	for _, src := range s.Sources {
		if src == nil {
			continue
		}
		text, ok, err := src.Text(ctx, db, tenantID, ev)
		if err != nil {
			return "", false, err
		}
		if ok {
			return text, true, nil
		}
	}
	return "", false, nil
}

// checkQuotes rejects a quote that is missing from available source text and
// returns a warning for each quote whose source text is not stored.
func (s *Service) checkQuotes(ctx context.Context, db *gorm.DB, tenantID string, evidence []Evidence) ([]string, error) {
	warnings := []string{}
	for i, ev := range evidence {
		if strings.TrimSpace(ev.Quote) == "" {
			continue
		}
		text, ok, err := s.sourceText(ctx, db, tenantID, ev)
		if err != nil {
			return nil, fmt.Errorf("source text for evidence %d: %w", i+1, err)
		}
		if !ok {
			warnings = append(warnings, UncheckedQuoteWarning(ev))
			continue
		}
		if !QuoteFound(text, ev.Quote) {
			return nil, invalidf("evidence %d: the quote was not found in the source text", i+1)
		}
	}
	return warnings, nil
}

func marshal(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

func decodeEvidence(s string) []Evidence {
	var out []Evidence
	if strings.TrimSpace(s) != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func decodeWarnings(s string) []string {
	out := []string{}
	if strings.TrimSpace(s) != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func hasEdit(p *models.Proposal) bool {
	return !isEmptyJSON(json.RawMessage(p.Edited))
}

// FinalContent is the content an approval applies: the reviewer's edit when
// there is one, else the AI's content.
func FinalContent(p *models.Proposal) json.RawMessage {
	if hasEdit(p) {
		return json.RawMessage(p.Edited)
	}
	return json.RawMessage(p.Content)
}

func (s *Service) create(ctx context.Context, db *gorm.DB, tenantID string, in NewProposal) (*models.Proposal, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, invalidf("tenant is required")
	}
	if err := ValidateNew(in); err != nil {
		return nil, err
	}
	hook, ok := s.Hooks[in.Type]
	if !ok {
		return nil, ErrNoHook
	}
	if err := hook.Validate(in.Content); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	quoteWarnings, err := s.checkQuotes(ctx, db, tenantID, in.Evidence)
	if err != nil {
		return nil, err
	}
	now := s.now()
	typ, fp := strings.TrimSpace(in.Type), strings.TrimSpace(in.Fingerprint)

	var out *models.Proposal
	err = clean(db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockFingerprint(tx, tenantID, typ, fp); err != nil {
			return err
		}
		var denied int64
		if err := tx.Model(&models.Proposal{}).
			Where("tenant_id = ? AND type = ? AND fingerprint = ? AND status = ?", tenantID, typ, fp, StatusDenied).
			Count(&denied).Error; err != nil {
			return err
		}
		if denied > 0 {
			return ErrSuppressed
		}

		var existing models.Proposal
		err := tx.Where("tenant_id = ? AND type = ? AND fingerprint = ? AND status = ?", tenantID, typ, fp, StatusProposed).
			Order("created_at").First(&existing).Error
		switch {
		case err == nil:
			merged := mergeEvidence(decodeEvidence(existing.Evidence), in.Evidence)
			warnings := mergeWarnings(decodeWarnings(existing.Warnings), quoteWarnings, existing.Confidence, merged, now)
			existing.Evidence, existing.Warnings, existing.UpdatedAt = marshal(merged), marshal(warnings), now
			if err := tx.Model(&existing).Select("evidence", "warnings", "updated_at").Updates(&existing).Error; err != nil {
				return err
			}
			out = &existing
			return nil
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}

		warnings := mergeWarnings(nil, quoteWarnings, in.Confidence, in.Evidence, now)
		p := models.Proposal{
			TenantBaseModel:  models.TenantBaseModel{TenantID: tenantID},
			Type:             typ,
			Status:           StatusProposed,
			Feature:          strings.TrimSpace(in.Feature),
			RunID:            in.RunID,
			SubjectKind:      strings.TrimSpace(in.SubjectKind),
			SubjectID:        in.SubjectID,
			Fingerprint:      fp,
			Summary:          strings.TrimSpace(in.Summary),
			Content:          compactJSON(in.Content),
			Confidence:       in.Confidence,
			ConfidenceReason: strings.TrimSpace(in.ConfidenceReason),
			Evidence:         marshal(mergeEvidence(nil, in.Evidence)),
			Warnings:         marshal(warnings),
			Model:            in.Model,
			Edited:           "null",
			Band:             Band(in.Confidence),
		}
		p.CreatedAt, p.UpdatedAt = now, now
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		out = &p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func lockProposal(tx *gorm.DB, tenantID string, id uuid.UUID) (*models.Proposal, error) {
	var p models.Proposal
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// allowed asks HasPermission; with no checker wired it fails closed.
func (s *Service) allowed(db *gorm.DB, actor profiles.Actor, code string) (bool, error) {
	if s.HasPermission == nil || actor.UserID == uuid.Nil || strings.TrimSpace(actor.TenantID) == "" {
		return false, nil
	}
	if actor.User != nil && actor.User.TenantID != "" && actor.User.TenantID != actor.TenantID {
		return false, nil
	}
	return s.HasPermission(clean(db), actor.UserID, code)
}

// reviewHook returns the hook for the proposal after checking the actor holds
// its permission.
func (s *Service) reviewHook(db *gorm.DB, actor profiles.Actor, p *models.Proposal) (ApprovalHook, error) {
	hook, ok := s.Hooks[p.Type]
	if !ok {
		return nil, ErrNoHook
	}
	ok, err := s.allowed(db, actor, hook.Permission())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	return hook, nil
}

// validateFinal checks reviewer-edited or final content: valid JSON, the
// hook's own rules and the protected-attribute filter.
func validateFinal(hook ApprovalHook, raw json.RawMessage) error {
	if err := validJSON(raw, "edited content"); err != nil {
		return err
	}
	if err := hook.Validate(raw); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return checkProtected(raw)
}

func checkReason(reason string) error {
	if utf8.RuneCountInString(reason) > maxReasonRunes {
		return invalidf("reason is too long")
	}
	return nil
}

func (s *Service) saveEdit(db *gorm.DB, actor profiles.Actor, id uuid.UUID, edited json.RawMessage) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		p, err := lockProposal(tx, actor.TenantID, id)
		if err != nil {
			return err
		}
		hook, err := s.reviewHook(tx, actor, p)
		if err != nil {
			return err
		}
		if p.Status != StatusProposed {
			return ErrNotPending
		}
		now := s.now()
		updates := map[string]interface{}{"edited": "null", "edited_by": nil, "edited_at": nil, "updated_at": now}
		if !isEmptyJSON(edited) {
			if err := validateFinal(hook, edited); err != nil {
				return err
			}
			updates["edited"], updates["edited_by"], updates["edited_at"] = compactJSON(edited), actor.UserID, now
		}
		if err := tx.Model(&models.Proposal{}).Where("tenant_id = ? AND id = ?", actor.TenantID, p.ID).Updates(updates).Error; err != nil {
			return err
		}
		return audit(tx, actor, "PROPOSAL_EDIT", p, map[string]interface{}{"edited": updates["edited"] != "null"})
	})
}

func (s *Service) approve(db *gorm.DB, actor profiles.Actor, id uuid.UUID, edited json.RawMessage, reason string) (*models.Proposal, error) {
	reason = strings.TrimSpace(reason)
	if err := checkReason(reason); err != nil {
		return nil, err
	}
	var out *models.Proposal
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		p, err := lockProposal(tx, actor.TenantID, id)
		if err != nil {
			return err
		}
		hook, err := s.reviewHook(tx, actor, p)
		if err != nil {
			return err
		}
		if p.Status != StatusProposed {
			return ErrNotPending
		}
		now := s.now()
		uid := actor.UserID
		if !isEmptyJSON(edited) {
			p.Edited, p.EditedBy, p.EditedAt = compactJSON(edited), &uid, &now
		}
		final := FinalContent(p)
		if err := validateFinal(hook, final); err != nil {
			return err
		}
		p.Status, p.DecidedBy, p.DecidedAt, p.Reason, p.UpdatedAt = StatusApproved, &uid, &now, reason, now
		if err := hook.Apply(tx, actor, p, final); err != nil {
			return err
		}
		if err := tx.Model(&models.Proposal{}).Where("tenant_id = ? AND id = ?", actor.TenantID, p.ID).
			Select("status", "decided_by", "decided_at", "reason", "edited", "edited_by", "edited_at", "updated_at").
			Updates(p).Error; err != nil {
			return err
		}
		n, err := s.supersede(tx, p, now)
		if err != nil {
			return err
		}
		out = p
		return audit(tx, actor, "PROPOSAL_APPROVE", p, map[string]interface{}{"edited": hasEdit(p), "superseded": n})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) deny(db *gorm.DB, actor profiles.Actor, id uuid.UUID, reason string) (*models.Proposal, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, ErrReasonEmpty
	}
	if err := checkReason(reason); err != nil {
		return nil, err
	}
	var out *models.Proposal
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		p, err := lockProposal(tx, actor.TenantID, id)
		if err != nil {
			return err
		}
		if _, err := s.reviewHook(tx, actor, p); err != nil {
			return err
		}
		if p.Status != StatusProposed {
			return ErrNotPending
		}
		now := s.now()
		uid := actor.UserID
		expires := now.Add(s.retention())
		p.Status, p.DecidedBy, p.DecidedAt, p.Reason, p.ExpiresAt, p.UpdatedAt = StatusDenied, &uid, &now, reason, &expires, now
		if err := tx.Model(&models.Proposal{}).Where("tenant_id = ? AND id = ?", actor.TenantID, p.ID).
			Select("status", "decided_by", "decided_at", "reason", "expires_at", "updated_at").
			Updates(p).Error; err != nil {
			return err
		}
		n, err := s.supersede(tx, p, now)
		if err != nil {
			return err
		}
		out = p
		return audit(tx, actor, "PROPOSAL_DENY", p, map[string]interface{}{"edited": hasEdit(p), "superseded": n})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// supersede rule: when a proposal is decided (approved or denied), every other
// PROPOSED proposal in the tenant with the same type, the same subject (kind
// and id, or no subject) and the same fingerprint becomes SUPERSEDED. The
// decision answers the same claim, so those rows must not stay in the inbox.
// Create normally merges such duplicates into one row, so this only catches
// rows written outside Create or before the merge rule existed. Proposals for
// the same subject with a different fingerprint are a different claim and are
// left alone.
func (s *Service) supersede(tx *gorm.DB, p *models.Proposal, now time.Time) (int64, error) {
	q := tx.Model(&models.Proposal{}).
		Where("tenant_id = ? AND type = ? AND fingerprint = ? AND status = ? AND id <> ?", p.TenantID, p.Type, p.Fingerprint, StatusProposed, p.ID)
	if p.SubjectID != nil {
		q = q.Where("subject_kind = ? AND subject_id = ?", p.SubjectKind, *p.SubjectID)
	} else {
		q = q.Where("subject_id IS NULL")
	}
	res := q.Updates(map[string]interface{}{"status": StatusSuperseded, "updated_at": now})
	return res.RowsAffected, res.Error
}

// AuditResource is the audit_logs.resource value for proposal decisions.
const AuditResource = "proposals"

// audit writes a row to the existing audit log. Details hold identifiers and
// flags only, never content, quotes, summaries or reasons, because the audit
// log is readable by roles that may not see the claim itself.
func audit(tx *gorm.DB, actor profiles.Actor, action string, p *models.Proposal, extra map[string]interface{}) error {
	if actor.UserID == uuid.Nil {
		return nil
	}
	details := map[string]interface{}{
		"type": p.Type, "feature": p.Feature, "status": p.Status, "subject_kind": p.SubjectKind,
	}
	if p.SubjectID != nil {
		details["subject_id"] = p.SubjectID.String()
	}
	if p.RunID != nil {
		details["run_id"] = p.RunID.String()
	}
	for k, v := range extra {
		details[k] = v
	}
	row := models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		UserID:          actor.UserID,
		Action:          action,
		Resource:        AuditResource,
		ResourceID:      p.ID.String(),
		Details:         marshal(details),
	}
	return clean(tx).Create(&row).Error
}

// reviewableTypes returns the registered types whose permission the actor holds.
func (s *Service) reviewableTypes(db *gorm.DB, actor profiles.Actor) ([]string, error) {
	byCode := map[string]bool{}
	out := []string{}
	for typ, h := range s.Hooks {
		code := h.Permission()
		ok, seen := byCode[code]
		if !seen {
			var err error
			if ok, err = s.allowed(db, actor, code); err != nil {
				return nil, err
			}
			byCode[code] = ok
		}
		if ok {
			out = append(out, typ)
		}
	}
	sort.Strings(out)
	return out, nil
}

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

func (s *Service) list(db *gorm.DB, actor profiles.Actor, f ListFilter) ([]models.Proposal, int64, error) {
	types, err := s.reviewableTypes(db, actor)
	if err != nil {
		return nil, 0, err
	}
	if len(types) == 0 {
		return []models.Proposal{}, 0, nil
	}
	q := clean(db).Model(&models.Proposal{}).Where("tenant_id = ? AND type IN ?", actor.TenantID, types)
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.Type != "" {
		q = q.Where("type = ?", f.Type)
	}
	if f.Feature != "" {
		q = q.Where("feature = ?", f.Feature)
	}
	if f.SubjectKind != "" {
		q = q.Where("subject_kind = ?", f.SubjectKind)
	}
	if f.SubjectID != nil {
		q = q.Where("subject_id = ?", *f.SubjectID)
	}
	if f.RunID != nil {
		q = q.Where("run_id = ?", *f.RunID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	out := []models.Proposal{}
	if err := q.Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *Service) get(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*models.Proposal, error) {
	var p models.Proposal
	err := clean(db).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// a proposal the actor may not review is reported as not found, so its
	// existence is not revealed
	if _, err := s.reviewHook(db, actor, &p); err != nil {
		if errors.Is(err, ErrNoHook) || errors.Is(err, ErrForbidden) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

const purgeBatch = 200

// Purge clears the content of DENIED proposals whose retention (ExpiresAt) has
// passed, in every tenant: Content and Edited become JSON null, evidence
// quotes are removed, Summary and ConfidenceReason are emptied, and PurgedAt is
// set. Fingerprint, Type, Feature, Subject, Status, the reviewer's Reason,
// Evidence sources (URL, document, page) and all dates are kept, so the denied
// claim stays suppressed. It returns how many proposals were purged. Run it
// from a periodic job.
func (s *Service) Purge(ctx context.Context, db *gorm.DB) (int, error) {
	now := s.now()
	total := 0
	for {
		var batch []models.Proposal
		if err := clean(db).WithContext(ctx).
			Where("status = ? AND purged_at IS NULL AND expires_at IS NOT NULL AND expires_at <= ?", StatusDenied, now).
			Order("expires_at").Limit(purgeBatch).Find(&batch).Error; err != nil {
			return total, err
		}
		for _, p := range batch {
			evidence := decodeEvidence(p.Evidence)
			for i := range evidence {
				evidence[i].Quote = ""
			}
			if evidence == nil {
				evidence = []Evidence{}
			}
			if err := clean(db).WithContext(ctx).Model(&models.Proposal{}).
				Where("tenant_id = ? AND id = ? AND purged_at IS NULL", p.TenantID, p.ID).
				Updates(map[string]interface{}{
					"content": "null", "edited": "null", "summary": "", "confidence_reason": "",
					"evidence": marshal(evidence), "purged_at": now,
				}).Error; err != nil {
				return total, err
			}
			total++
		}
		if len(batch) < purgeBatch {
			return total, nil
		}
	}
}

// CheckPermission is a ready HasPermission implementation on the existing
// RBAC rules (super_admin, role permissions, per-user overrides). It loads the
// user by id; an unknown or inactive user has no permission.
func CheckPermission(db *gorm.DB, userID uuid.UUID, code string) (bool, error) {
	var u models.User
	err := clean(db).Preload("PermissionOverrides.Permission").Where("id = ?", userID).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !u.IsActive {
		return false, nil
	}
	return services.UserHasPermission(clean(db), &u, code), nil
}
