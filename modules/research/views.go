package research

import (
	"encoding/json"
	"strings"
	"time"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/profiles"
	"backend/modules/proposals"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Spend is the company's research spending in the cap window.
type Spend struct {
	PeriodDays    int   `json:"period_days"`
	SpentMicroUSD int64 `json:"spent_micro_usd"`
	CapMicroUSD   int64 `json:"cap_micro_usd"`
}

// Overview is the research tab of one company.
type Overview struct {
	Available          bool   `json:"available"`
	UnavailableReason  string `json:"unavailable_reason"`
	CanStart           bool   `json:"can_start"`
	StartBlockedReason string `json:"start_blocked_reason"`
	Runs               []Run  `json:"runs"`
	Spend              Spend  `json:"spend"`
	PendingCount       int64  `json:"pending_count"`
}

// Run is one research run as the API shows it.
type Run struct {
	ID            uuid.UUID  `json:"id"`
	Status        string     `json:"status"`
	StopReason    string     `json:"stop_reason"`
	Message       string     `json:"message"`
	Reason        string     `json:"reason"`
	Focus         string     `json:"focus"`
	Trigger       string     `json:"trigger"`
	StartedBy     uuid.UUID  `json:"started_by"`
	StartedByName string     `json:"started_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	CostMicroUSD  int64      `json:"cost_micro_usd"`
	Searches      int64      `json:"searches"`
	Fetches       int64      `json:"fetches"`
	ProposalCount int64      `json:"proposal_count"`
	CanCancel     bool       `json:"can_cancel"`
}

// maxOverviewRuns is how many runs the overview lists.
const maxOverviewRuns = 20

// viewer is who is looking, with the permissions that change what they see.
type viewer struct {
	actor profiles.Actor
	pep   bool // research.pep
	docs  map[uuid.UUID]docAccess
	db    *gorm.DB
}

type docAccess struct {
	ok    bool
	title string
}

func (s *Service) newViewer(db *gorm.DB, actor profiles.Actor) *viewer {
	return &viewer{actor: actor, pep: s.allowed(db, actor.UserID, PermPEP), docs: map[uuid.UUID]docAccess{}, db: db}
}

// canOpen reports whether the viewer may open a document of the tenant.
func (v *viewer) canOpen(id uuid.UUID) bool { return v.doc(id).ok }

func (v *viewer) doc(id uuid.UUID) docAccess {
	if d, seen := v.docs[id]; seen {
		return d
	}
	d := docAccess{}
	u := v.actor.User
	if u != nil && u.TenantID == v.actor.TenantID {
		var doc models.Document
		if clean(v.db).Where("tenant_id = ? AND id = ? AND status <> ?", v.actor.TenantID, id, "deleted").Take(&doc).Error == nil &&
			services.CanAccessDocument(clean(v.db), u, &doc) {
			d = docAccess{ok: true, title: doc.Title}
		}
	}
	v.docs[id] = d
	return d
}

// mayCancel mirrors agents.Engine.Cancel: the starter or an admin.
func mayCancel(actor profiles.Actor, startedBy uuid.UUID) bool {
	if actor.UserID == startedBy {
		return true
	}
	u := actor.User
	if u == nil || u.ID != actor.UserID || u.TenantID != actor.TenantID || !u.IsActive {
		return false
	}
	return u.RoleSlug == "admin" || u.RoleSlug == "super_admin"
}

// runMessage is the plain-English outcome of a finished run.
func runMessage(status, stop string) string {
	switch agents.RunStatus(status) {
	case agents.RunSucceeded:
		return "Research finished."
	case agents.RunCancelled:
		return "Research was cancelled."
	case agents.RunReduced:
		switch stop {
		case agents.StopBudgetCost:
			return "Research stopped early because it reached its spending limit. The suggestions found so far are kept."
		case agents.StopBudgetWall:
			return "Research stopped early because it reached its time limit. The suggestions found so far are kept."
		case agents.StopProviderUnavailable:
			return "Research stopped early because the AI service was unavailable for too long. The suggestions found so far are kept."
		}
		return "Research stopped early because it reached its step limit. The suggestions found so far are kept."
	case agents.RunFailed:
		switch stop {
		case agents.StopForbidden:
			return "Research stopped because the person who started it no longer has permission."
		case agents.StopRefusal:
			return "The AI declined to research this company."
		case agents.StopNotConfigured:
			return "Research is not set up on this server."
		case agents.StopStuck:
			return "Research stopped because the server was interrupted too many times. You can start it again."
		case agents.StopProviderUnavailable:
			return "Research stopped because the AI service was unavailable for too long. You can start it again."
		case agents.StopBudgetCost, agents.StopBudgetTurns, agents.StopBudgetToolCalls, agents.StopBudgetTokens, agents.StopBudgetWall:
			return "Research reached its limits before it found anything to suggest."
		}
		return "Research failed. You can start it again."
	}
	return ""
}

// runViews converts runs for the viewer.
func (s *Service) runViews(db *gorm.DB, v *viewer, runs []models.AgentRun) ([]Run, error) {
	out := make([]Run, 0, len(runs))
	if len(runs) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(runs))
	users := []uuid.UUID{}
	for _, r := range runs {
		ids = append(ids, r.ID)
		users = append(users, r.StartedBy)
	}
	// suggestion counts; PEP suggestions are counted only for viewers who may see them
	type countRow struct {
		RunID uuid.UUID
		N     int64
	}
	var counts []countRow
	q := clean(db).Model(&models.Proposal{}).Select("run_id, COUNT(*) AS n").
		Where("tenant_id = ? AND run_id IN ? AND feature = ?", v.actor.TenantID, ids, Feature)
	if !v.pep {
		q = q.Where("type <> ?", TypePEP)
	}
	if !s.allowed(db, v.actor.UserID, profiles.PermViewSensitive) {
		q = q.Where("type <> ?", TypeNote)
	}
	if err := q.Group("run_id").Scan(&counts).Error; err != nil {
		return nil, err
	}
	byRun := map[uuid.UUID]int64{}
	for _, c := range counts {
		byRun[c.RunID] = c.N
	}
	var people []models.User
	if err := clean(db).Select("id", "first_name", "last_name").Where("tenant_id = ? AND id IN ?", v.actor.TenantID, users).Find(&people).Error; err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	for _, u := range people {
		names[u.ID] = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	for _, r := range runs {
		var in runInput
		_ = json.Unmarshal([]byte(r.Input), &in)
		var sp agents.Spent
		_ = json.Unmarshal([]byte(r.Spent), &sp)
		trigger := in.Trigger
		if trigger == "" {
			trigger = TriggerManual
		}
		terminal := agents.RunStatus(r.Status).Terminal()
		out = append(out, Run{
			ID: r.ID, Status: r.Status, StopReason: r.StopReason, Message: runMessage(r.Status, r.StopReason),
			Reason: r.Reason, Focus: in.Focus, Trigger: trigger, StartedBy: r.StartedBy, StartedByName: names[r.StartedBy],
			CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, CostMicroUSD: r.CostMicro,
			Searches: sp.Searches, Fetches: sp.Fetches, ProposalCount: byRun[r.ID],
			CanCancel: !terminal && mayCancel(v.actor, r.StartedBy),
		})
	}
	return out, nil
}

// Overview builds the research tab of a company.
func (s *Service) Overview(db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) (*Overview, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	if _, err := liveCompany(db, actor.TenantID, companyID); err != nil {
		return nil, err
	}
	v := s.newViewer(db, actor)
	out := &Overview{Runs: []Run{}, Spend: Spend{PeriodDays: PeriodDays, CapMicroUSD: s.cfg.CompanyCapMicroUSD}}
	out.Available, out.UnavailableReason = s.Availability(actor.TenantID)

	var runs []models.AgentRun
	if err := clean(db).Where("tenant_id = ? AND agent = ? AND subject_kind = ? AND subject_id = ?", actor.TenantID, AgentName, SubjectAccount, companyID).
		Order("created_at DESC, id DESC").Limit(maxOverviewRuns).Find(&runs).Error; err != nil {
		return nil, err
	}
	views, err := s.runViews(db, v, runs)
	if err != nil {
		return nil, err
	}
	out.Runs = views

	spent, err := s.CompanySpend(db, actor.TenantID, companyID)
	if err != nil {
		return nil, err
	}
	out.Spend.SpentMicroUSD = spent

	active := false
	for _, r := range runs {
		if !agents.RunStatus(r.Status).Terminal() {
			active = true
		}
	}
	switch {
	case !out.Available:
		out.StartBlockedReason = out.UnavailableReason
	case !s.allowed(db, actor.UserID, profiles.PermManage):
		out.StartBlockedReason = "You need permission to manage profiles to start research."
	case active:
		out.StartBlockedReason = "Research is already running for this company."
	case s.remaining(spent) < minRunMicroUSD:
		out.StartBlockedReason = "This company has reached its research spending limit for the last 30 days."
	default:
		out.CanStart = true
	}

	n, err := s.pendingCount(db, v, companyID)
	if err != nil {
		return nil, err
	}
	out.PendingCount = n
	return out, nil
}

// maxPendingScan bounds the proposals read to count pending suggestions.
const maxPendingScan = 500

// pendingCount counts research suggestions on the company that the viewer may
// review: types whose permission they hold, and no cited document they may
// not open (the same rule as the proposals inbox). Nothing is audited here:
// no content is shown.
func (s *Service) pendingCount(db *gorm.DB, v *viewer, companyID uuid.UUID) (int64, error) {
	types := []string{}
	if s.allowed(db, v.actor.UserID, profiles.PermManage) {
		types = append(types, TypeField, TypePerson, TypeSignal)
	}
	if s.allowed(db, v.actor.UserID, profiles.PermViewSensitive) {
		types = append(types, TypeNote)
	}
	if v.pep {
		types = append(types, TypePEP)
	}
	if len(types) == 0 {
		return 0, nil
	}
	var rows []models.Proposal
	if err := clean(db).Select("id", "evidence").
		Where("tenant_id = ? AND feature = ? AND subject_kind = ? AND subject_id = ? AND status = ? AND type IN ?",
			v.actor.TenantID, Feature, SubjectAccount, companyID, proposals.StatusProposed, types).
		Limit(maxPendingScan).Find(&rows).Error; err != nil {
		return 0, err
	}
	var n int64
	for _, p := range rows {
		var ev []proposals.Evidence
		_ = json.Unmarshal([]byte(p.Evidence), &ev)
		ok := true
		for _, e := range ev {
			if e.Kind == proposals.EvidenceDocument && (e.DocumentID == nil || !v.canOpen(*e.DocumentID)) {
				ok = false
				break
			}
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// GetRun returns one research run with its log, as the viewer may see it.
func (s *Service) GetRun(db *gorm.DB, actor profiles.Actor, runID uuid.UUID) (*Run, []Step, error) {
	if !actorOK(actor) {
		return nil, nil, ErrNotFound
	}
	run, err := loadRun(db, actor.TenantID, runID)
	if err != nil {
		return nil, nil, err
	}
	v := s.newViewer(db, actor)
	views, err := s.runViews(db, v, []models.AgentRun{*run})
	if err != nil {
		return nil, nil, err
	}
	steps, err := s.steps(db, v, run)
	if err != nil {
		return nil, nil, err
	}
	return &views[0], steps, nil
}

// RunView converts one run for the viewer.
func (s *Service) RunView(db *gorm.DB, actor profiles.Actor, run *models.AgentRun) (*Run, error) {
	views, err := s.runViews(db, s.newViewer(db, actor), []models.AgentRun{*run})
	if err != nil {
		return nil, err
	}
	return &views[0], nil
}
