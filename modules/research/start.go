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

// Advisory lock namespaces (proposals use 7341).
const (
	startLockNamespace = 7342 // one start at a time per company
	briefLockNamespace = 7343 // one brief decision at a time per report
)

// Report statuses.
const (
	ReportRunning   = "RUNNING"
	ReportSucceeded = "SUCCEEDED"
	ReportReduced   = "REDUCED"
	ReportFailed    = "FAILED"
	ReportCancelled = "CANCELLED"
)

// StartInput is a request to research a company.
type StartInput struct {
	Reason  string // why; required
	Focus   string // what to look for; optional, sent to the web sections as data
	Trigger string // TriggerManual (default), TriggerCompanyCreated or TriggerCapture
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
	switch in.Trigger {
	case TriggerManual, TriggerCompanyCreated, TriggerCapture:
	default:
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

// CompanySpend is what research spent on a company in the last PeriodDays
// days, over all research agents, from the ai_calls ledger joined to the
// research runs on it. Calls made inside tools are in the ledger with the run
// id too.
func (s *Service) CompanySpend(db *gorm.DB, tenantID string, companyID uuid.UUID) (int64, error) {
	since := s.now().AddDate(0, 0, -PeriodDays)
	var n int64
	err := clean(db).Raw(`SELECT COALESCE(SUM(c.cost_micro_usd), 0) FROM ai_calls c
		JOIN agent_runs r ON r.id = c.run_id AND r.tenant_id = c.tenant_id
		WHERE c.tenant_id = ? AND r.tenant_id = ? AND r.agent IN ? AND r.subject_kind = ? AND r.subject_id = ? AND c.at >= ?`,
		tenantID, tenantID, agentNames(), SubjectAccount, companyID, since).Scan(&n).Error
	return n, err
}

// remaining is what a new report may spend on the company now: the report
// cap, or less when less is left under the company cap.
func (s *Service) remaining(spent int64) int64 {
	left := s.cfg.CompanyCapMicroUSD - spent
	if left > s.cfg.RunCapMicroUSD {
		left = s.cfg.RunCapMicroUSD
	}
	return left
}

// StartReport starts research on a company: a report with six sections. The
// five web sections start at once; the brief starts when they have ended.
//
// The actor needs profiles.manage; the company must be live in the actor's
// tenant; only one report per company may be unfinished; and the report's
// budget is lowered to what is left under the company's 30-day cap, with
// every section's share scaled with it.
//
// The one-report rule is race-safe twice over: the check and the insert run
// while a transaction-scoped advisory lock on the company is held, and a
// partial unique index allows one RUNNING report per company.
func (s *Service) StartReport(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID, in StartInput) (*models.ResearchReport, error) {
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
	// a report whose runs have all ended is settled first, so it does not
	// block a new one
	if err := s.refreshCompany(ctx, db, actor.TenantID, companyID); err != nil {
		return nil, err
	}
	pep := s.allowed(db, actor.UserID, PermPEP)

	var rep models.ResearchReport
	err := clean(db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A start already in progress for this company counts as running: a
		// try lock never waits, so concurrent starts cannot tie up the pool.
		var locked bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?, hashtext(?))", startLockNamespace, actor.TenantID+"|"+companyID.String()).Scan(&locked).Error; err != nil {
			return err
		}
		if !locked {
			return ErrAlreadyRunning
		}
		var n int64
		if err := tx.Model(&models.ResearchReport{}).Where("tenant_id = ? AND company_id = ? AND status = ?", actor.TenantID, companyID, ReportRunning).
			Count(&n).Error; err != nil {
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
		if left < minReportMicroUSD {
			return ErrSpendCap
		}
		rep = models.ResearchReport{
			TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID}, CompanyID: companyID, Status: ReportRunning,
			Trigger: in.Trigger, Reason: in.Reason, Focus: in.Focus, StartedBy: actor.UserID, CapMicroUSD: left, PEP: pep,
		}
		if err := tx.Create(&rep).Error; err != nil {
			if strings.Contains(err.Error(), "ux_research_reports_running") {
				return ErrAlreadyRunning
			}
			return err
		}
		for _, sp := range sectionSpecs {
			sec := models.ResearchSection{
				TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID}, ReportID: rep.ID, Key: sp.key,
				CapMicroUSD: left * sp.permille / 1000,
			}
			if err := tx.Create(&sec).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.startSections(ctx, db, actor, &rep)
	if err := s.refreshReport(ctx, db, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// startSections starts the web section runs of a new report. A section that
// cannot be started is marked FAILED with a message; one that comes after a
// cancel is marked CANCELLED.
func (s *Service) startSections(ctx context.Context, db *gorm.DB, actor profiles.Actor, rep *models.ResearchReport) {
	for _, sp := range webSections() {
		mark := func(status, msg string) {
			if err := clean(db).Model(&models.ResearchSection{}).
				Where("tenant_id = ? AND report_id = ? AND key = ? AND run_id IS NULL", rep.TenantID, rep.ID, sp.key).
				Updates(map[string]any{"status": status, "message": msg}).Error; err != nil {
				s.log().Error("research: mark section", "report_id", rep.ID, "section", sp.key, "error", err)
			}
		}
		var cur models.ResearchReport
		if err := clean(db).Select("id", "cancelled_by").Where("tenant_id = ? AND id = ?", rep.TenantID, rep.ID).Take(&cur).Error; err == nil && cur.CancelledBy != nil {
			mark(ReportCancelled, "Research was cancelled before this section started.")
			continue
		}
		var sec models.ResearchSection
		if err := clean(db).Where("tenant_id = ? AND report_id = ? AND key = ?", rep.TenantID, rep.ID, sp.key).Take(&sec).Error; err != nil {
			s.log().Error("research: load section", "report_id", rep.ID, "section", sp.key, "error", err)
			continue
		}
		input, _ := json.Marshal(runInput{
			CompanyID: rep.CompanyID, ReportID: rep.ID, Section: sp.key, Focus: rep.Focus, Trigger: rep.Trigger, PEP: rep.PEP && sp.key == SectionPeople,
		})
		subject := rep.CompanyID
		id, err := s.engine.Start(ctx, clean(db), agents.StartRequest{
			Agent: sp.agent, Actor: actor, SubjectKind: SubjectAccount, SubjectID: &subject,
			Reason: rep.Reason, Input: input, Budget: &agents.Budget{MaxCostMicroUSD: sec.CapMicroUSD},
		})
		switch {
		case errors.Is(err, agents.ErrForbidden):
			mark(ReportFailed, "You no longer have permission to run research.")
			continue
		case err != nil:
			s.log().Error("research: start section", "report_id", rep.ID, "section", sp.key, "error", err)
			mark(ReportFailed, "This section could not be started.")
			continue
		}
		if err := clean(db).Model(&models.ResearchSection{}).Where("tenant_id = ? AND id = ?", rep.TenantID, sec.ID).
			Update("run_id", id).Error; err != nil {
			s.log().Error("research: link section run", "report_id", rep.ID, "section", sp.key, "error", err)
		}
	}
	// A run that ended before its section was linked could not start the
	// brief; this covers that case (it does nothing while sections run).
	if err := s.maybeStartBrief(ctx, db, rep.TenantID, rep.ID); err != nil {
		s.log().Error("research: brief after start", "report_id", rep.ID, "error", err)
	}
}

// autoStartTimeout bounds a background start.
const autoStartTimeout = 30 * time.Second

// background runs a start in the background, so it never delays or fails the
// request that triggered it.
func (s *Service) background(ctx context.Context, what string, companyID uuid.UUID, fn func(context.Context) error) {
	bg := context.WithoutCancel(ctx)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.log().Error("research: "+what+" panicked", "company_id", companyID)
			}
		}()
		c, cancel := context.WithTimeout(bg, autoStartTimeout)
		defer cancel()
		if err := fn(c); err != nil {
			s.log().Error("research: "+what+" failed", "company_id", companyID, "error", err)
		}
	}()
}

// OnCompanyCreated is the hook for a company created through the profiles or
// accounts API. When auto start is on, it starts research on the new company
// in the background. It does nothing when research is unavailable or the
// creator may not start research.
func (s *Service) OnCompanyCreated(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) {
	if s == nil || !s.cfg.AutoOnCreate {
		return
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return
	}
	s.background(ctx, "auto start", companyID, func(c context.Context) error {
		return s.StartForNewCompany(c, db, actor, companyID)
	})
}

// StartForNewCompany is the synchronous part of OnCompanyCreated. Being
// unavailable, not allowed, already running or over the cap is not an error.
func (s *Service) StartForNewCompany(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) error {
	return s.autoStart(ctx, db, actor, companyID, StartInput{Reason: "Company created", Trigger: TriggerCompanyCreated}, false)
}

// OnCompanyCaptured is the hook for a confirmed capture or a saved lead form
// with a company. It starts a report in the background only when auto start
// is on, nothing is running and the company has no report from the last 30
// days. It never delays or fails the capture.
func (s *Service) OnCompanyCaptured(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) {
	if s == nil || !s.cfg.AutoOnCreate {
		return
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return
	}
	s.background(ctx, "capture start", companyID, func(c context.Context) error {
		return s.StartForCapture(c, db, actor, companyID)
	})
}

// StartForCapture is the synchronous part of OnCompanyCaptured.
func (s *Service) StartForCapture(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) error {
	return s.autoStart(ctx, db, actor, companyID, StartInput{Reason: "Capture confirmed", Trigger: TriggerCapture}, true)
}

// autoStart starts a report for an automatic trigger. With skipRecent, a
// company that has any report from the last PeriodDays days is left alone.
func (s *Service) autoStart(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID, in StartInput, skipRecent bool) error {
	if s == nil || !s.cfg.AutoOnCreate {
		return nil
	}
	if ok, _ := s.Availability(actor.TenantID); !ok {
		return nil
	}
	if !actorOK(actor) || !s.allowed(db, actor.UserID, profiles.PermManage) {
		return nil
	}
	if skipRecent {
		var n int64
		if err := clean(db).WithContext(ctx).Model(&models.ResearchReport{}).
			Where("tenant_id = ? AND company_id = ? AND created_at >= ?", actor.TenantID, companyID, s.now().AddDate(0, 0, -PeriodDays)).
			Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
	}
	_, err := s.StartReport(ctx, db, actor, companyID, in)
	switch {
	case err == nil, errors.Is(err, ErrAlreadyRunning), errors.Is(err, ErrSpendCap), errors.Is(err, ErrForbidden),
		errors.Is(err, ErrUnavailable), errors.Is(err, ErrNotFound):
		return nil
	}
	return err
}

// loadReport loads a report of the tenant.
func loadReport(db *gorm.DB, tenantID string, id uuid.UUID) (*models.ResearchReport, error) {
	var rep models.ResearchReport
	err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&rep).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rep, nil
}

// CancelReport asks every running section of a report to stop. Only the
// person who started it or an admin may cancel. A brief that has not started
// will not start.
func (s *Service) CancelReport(ctx context.Context, db *gorm.DB, actor profiles.Actor, reportID uuid.UUID) (*models.ResearchReport, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	rep, err := loadReport(db, actor.TenantID, reportID)
	if err != nil {
		return nil, err
	}
	if !mayCancel(actor, rep.StartedBy) {
		return nil, ErrForbidden
	}
	if err := s.refreshReport(ctx, db, rep); err != nil {
		return nil, err
	}
	if rep.Status != ReportRunning || rep.CancelledBy != nil {
		return nil, ErrFinished
	}
	res := clean(db).WithContext(ctx).Model(&models.ResearchReport{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND cancelled_by IS NULL", actor.TenantID, reportID, ReportRunning).
		Update("cancelled_by", actor.UserID)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrFinished
	}
	var secs []models.ResearchSection
	if err := clean(db).Where("tenant_id = ? AND report_id = ? AND run_id IS NOT NULL", actor.TenantID, reportID).Find(&secs).Error; err != nil {
		return nil, err
	}
	for _, sec := range secs {
		err := s.engine.Cancel(ctx, db, actor, *sec.RunID)
		switch {
		case err == nil, errors.Is(err, agents.ErrRunTerminal), errors.Is(err, agents.ErrRunNotFound):
		case errors.Is(err, agents.ErrCancelForbidden):
			return nil, ErrForbidden
		default:
			return nil, err
		}
	}
	if err := s.maybeStartBrief(ctx, db, actor.TenantID, reportID); err != nil {
		return nil, err
	}
	rep, err = loadReport(db, actor.TenantID, reportID)
	if err != nil {
		return nil, err
	}
	return rep, s.refreshReport(ctx, db, rep)
}

// loadRun loads a research run of the tenant (any section).
func loadRun(db *gorm.DB, tenantID string, runID uuid.UUID) (*models.AgentRun, error) {
	var run models.AgentRun
	err := clean(db).Where("tenant_id = ? AND id = ? AND agent IN ?", tenantID, runID, agentNames()).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}
