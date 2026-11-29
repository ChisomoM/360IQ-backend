package research

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// startLockNamespace keeps the start lock apart from other advisory locks
// (proposals use 7341).
const startLockNamespace = 7342

// activeStatuses are the statuses of a run that is not finished.
var activeStatuses = []string{string(agents.RunQueued), string(agents.RunRunning), string(agents.RunWaiting)}

// StartInput is a request to research a company.
type StartInput struct {
	Reason  string // why; required
	Focus   string // what to look for; optional, sent to the model as data
	Trigger string // TriggerManual (default) or TriggerCompanyCreated
}

func (in *StartInput) normalise() error {
	in.Reason, in.Focus = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Focus)
	if in.Reason == "" {
		return invalidf("Please say why you are starting research.")
	}
	if utf8.RuneCountInString(in.Reason) > maxTextRunes {
		return invalidf("The reason is too long (at most %d characters).", maxTextRunes)
	}
	if utf8.RuneCountInString(in.Focus) > maxTextRunes {
		return invalidf("The focus is too long (at most %d characters).", maxTextRunes)
	}
	if in.Trigger == "" {
		in.Trigger = TriggerManual
	}
	if in.Trigger != TriggerManual && in.Trigger != TriggerCompanyCreated {
		return invalidf("unknown trigger")
	}
	return nil
}

// liveCompany loads a company of the tenant that is not deleted or merged.
func liveCompany(db *gorm.DB, tenantID string, id uuid.UUID) (*models.Account, error) {
	var a models.Account
	err := clean(db).Select("id", "name").Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, id).Take(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// activeRuns counts unfinished research runs on a company.
func activeRuns(db *gorm.DB, tenantID string, companyID uuid.UUID) (int64, error) {
	var n int64
	err := clean(db).Model(&models.AgentRun{}).
		Where("tenant_id = ? AND agent = ? AND subject_kind = ? AND subject_id = ? AND status IN ?", tenantID, AgentName, SubjectAccount, companyID, activeStatuses).
		Count(&n).Error
	return n, err
}

// CompanySpend is what research spent on a company in the last PeriodDays
// days, from the ai_calls ledger joined to the research runs on it. Calls
// made inside tools are in the ledger with the run id too.
func (s *Service) CompanySpend(db *gorm.DB, tenantID string, companyID uuid.UUID) (int64, error) {
	since := s.now().AddDate(0, 0, -PeriodDays)
	var n int64
	err := clean(db).Raw(`SELECT COALESCE(SUM(c.cost_micro_usd), 0) FROM ai_calls c
		JOIN agent_runs r ON r.id = c.run_id AND r.tenant_id = c.tenant_id
		WHERE c.tenant_id = ? AND r.tenant_id = ? AND r.agent = ? AND r.subject_kind = ? AND r.subject_id = ? AND c.at >= ?`,
		tenantID, tenantID, AgentName, SubjectAccount, companyID, since).Scan(&n).Error
	return n, err
}

// remaining is what a new run may spend on the company now.
func (s *Service) remaining(spent int64) int64 {
	left := s.cfg.CompanyCapMicroUSD - spent
	if left > s.cfg.RunCapMicroUSD {
		left = s.cfg.RunCapMicroUSD
	}
	return left
}

// StartRun starts research on a company. The actor needs profiles.manage; the
// company must be live in the actor's tenant; only one research run per
// company may be unfinished; and the run's cost limit is lowered to what is
// left under the company's 30-day cap.
//
// The one-run rule is race-safe: the check and the insert run while a
// transaction-scoped advisory lock on the company is held, and the run is
// committed (by agents.Engine.Start on its own connection) before the lock is
// released. A second start that finds the lock taken is refused as already
// running; one that comes after the release sees the committed run.
func (s *Service) StartRun(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID, in StartInput) (*models.AgentRun, error) {
	if err := in.normalise(); err != nil {
		return nil, err
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return nil, ErrUnavailable
	}
	if !actorOK(actor) || !s.allowed(db, actor.UserID, profiles.PermManage) {
		return nil, ErrForbidden
	}
	if _, err := liveCompany(db, actor.TenantID, companyID); err != nil {
		return nil, err
	}
	input, err := json.Marshal(runInput{
		CompanyID: companyID, Focus: in.Focus, Trigger: in.Trigger, PEP: s.allowed(db, actor.UserID, PermPEP),
	})
	if err != nil {
		return nil, err
	}

	var runID uuid.UUID
	err = clean(db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A start already in progress for this company counts as a run: a try
		// lock never waits, so concurrent starts cannot tie up the pool.
		var locked bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?, hashtext(?))", startLockNamespace, actor.TenantID+"|"+companyID.String()).Scan(&locked).Error; err != nil {
			return err
		}
		if !locked {
			return ErrAlreadyRunning
		}
		n, err := activeRuns(tx, actor.TenantID, companyID)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadyRunning
		}
		spent, err := s.CompanySpend(tx, actor.TenantID, companyID)
		if err != nil {
			return err
		}
		left := s.remaining(spent)
		if left < minRunMicroUSD {
			return ErrSpendCap
		}
		subject := companyID
		// Engine.Start commits the run on its own connection while this
		// transaction still holds the lock.
		id, err := s.engine.Start(ctx, clean(db), agents.StartRequest{
			Agent: AgentName, Actor: actor, SubjectKind: SubjectAccount, SubjectID: &subject,
			Reason: in.Reason, Input: input, Budget: &agents.Budget{MaxCostMicroUSD: left},
		})
		switch {
		case errors.Is(err, agents.ErrForbidden):
			return ErrForbidden
		case errors.Is(err, agents.ErrUnknownAgent):
			return ErrUnavailable
		case errors.Is(err, agents.ErrInvalidStart):
			return invalidf("The research request is not valid.")
		case err != nil:
			return err
		}
		runID = id
		return nil
	})
	if err != nil {
		return nil, err
	}
	var run models.AgentRun
	if err := clean(db).WithContext(ctx).Where("tenant_id = ? AND id = ?", actor.TenantID, runID).Take(&run).Error; err != nil {
		return nil, err
	}
	return &run, nil
}

// autoStartTimeout bounds the background start after a company is created.
const autoStartTimeout = 20 * time.Second

// OnCompanyCreated is the hook for profiles.Handler.OnCompanyCreated. When
// auto start is on, it starts research on the new company in the background,
// so it never delays or fails the create request. It does nothing when
// research is unavailable or the creator may not start research.
func (s *Service) OnCompanyCreated(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) {
	if s == nil || !s.cfg.AutoOnCreate {
		return
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.log().Error("research: auto start panicked", "company_id", companyID)
			}
		}()
		c, cancel := context.WithTimeout(bg, autoStartTimeout)
		defer cancel()
		if err := s.StartForNewCompany(c, db, actor, companyID); err != nil {
			s.log().Error("research: auto start failed", "company_id", companyID, "error", err)
		}
	}()
}

// StartForNewCompany is the synchronous part of OnCompanyCreated. Being
// unavailable, not allowed, already running or over the cap is not an error.
func (s *Service) StartForNewCompany(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) error {
	if !s.cfg.AutoOnCreate {
		return nil
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return nil
	}
	if !actorOK(actor) || !s.allowed(db, actor.UserID, profiles.PermManage) {
		return nil
	}
	_, err := s.StartRun(ctx, db, actor, companyID, StartInput{Reason: "Company created", Trigger: TriggerCompanyCreated})
	switch {
	case err == nil, errors.Is(err, ErrAlreadyRunning), errors.Is(err, ErrSpendCap), errors.Is(err, ErrForbidden),
		errors.Is(err, ErrUnavailable), errors.Is(err, ErrNotFound):
		return nil
	}
	return err
}

// CancelRun asks a research run to stop. Only the person who started it or an
// admin may cancel (agents.Engine.Cancel checks).
func (s *Service) CancelRun(ctx context.Context, db *gorm.DB, actor profiles.Actor, runID uuid.UUID) (*models.AgentRun, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	if _, err := loadRun(db, actor.TenantID, runID); err != nil {
		return nil, err
	}
	err := s.engine.Cancel(ctx, db, actor, runID)
	switch {
	case errors.Is(err, agents.ErrRunNotFound):
		return nil, ErrNotFound
	case errors.Is(err, agents.ErrCancelForbidden):
		return nil, ErrForbidden
	case errors.Is(err, agents.ErrRunTerminal):
		return nil, ErrFinished
	case err != nil:
		return nil, err
	}
	return loadRun(db, actor.TenantID, runID)
}

// loadRun loads a research run of the tenant.
func loadRun(db *gorm.DB, tenantID string, runID uuid.UUID) (*models.AgentRun, error) {
	var run models.AgentRun
	err := clean(db).Where("tenant_id = ? AND id = ? AND agent = ?", tenantID, runID, AgentName).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}
