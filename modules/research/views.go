package research

import (
	"context"
	"encoding/json"
	"errors"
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
	Available          bool            `json:"available"`
	UnavailableReason  string          `json:"unavailable_reason"`
	CanStart           bool            `json:"can_start"`
	StartBlockedReason string          `json:"start_blocked_reason"`
	Report             *Report         `json:"report"`
	History            []ReportSummary `json:"history"`
	Spend              Spend           `json:"spend"`
	PendingCount       int64           `json:"pending_count"`
}

// ReportSummary is a report in the history list.
type ReportSummary struct {
	ID            uuid.UUID  `json:"id"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason"`
	Trigger       string     `json:"trigger"`
	StartedByName string     `json:"started_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	CostMicroUSD  int64      `json:"cost_micro_usd"`
}

// Report is one report with its sections.
type Report struct {
	ReportSummary
	Message   string    `json:"message"`
	Focus     string    `json:"focus"`
	CanCancel bool      `json:"can_cancel"`
	Sections  []Section `json:"sections"`
}

// Section is one section of a report as the viewer may see it.
type Section struct {
	Key      string    `json:"key"`
	Title    string    `json:"title"`
	Status   string    `json:"status"`
	Message  string    `json:"message"`
	Summary  string    `json:"summary"`
	RunID    string    `json:"run_id"`
	Hidden   bool      `json:"hidden"`
	Findings []Finding `json:"findings"`
	Searched []string  `json:"searched"`
	Brief    *Brief    `json:"brief"`
}

// Finding is one finding as the viewer may see it.
type Finding struct {
	ID         uuid.UUID `json:"id"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	OccurredOn *string   `json:"occurred_on"`
	Tone       string    `json:"tone"`
	Verified   bool      `json:"verified"`
	Sources    []Source  `json:"sources"`
}

// Brief is the "For you" section's content.
type Brief struct {
	Overview    string   `json:"overview"`
	Fit         string   `json:"fit"`
	Connections string   `json:"connections"`
	Opening     string   `json:"opening"`
	NextSteps   []string `json:"next_steps"`
	Assumptions string   `json:"assumptions"`
}

// Section statuses.
const (
	SectionWaiting   = "WAITING"
	SectionRunning   = "RUNNING"
	SectionDone      = "DONE"
	SectionPartial   = "PARTIAL"
	SectionFailed    = "FAILED"
	SectionCancelled = "CANCELLED"
	SectionSkipped   = "SKIPPED"
)

// maxHistory is how many older reports the overview lists.
const maxHistory = 10

// startGrace: a web section still without a run this long after its report
// was created was lost while starting (the process stopped) and is failed.
const startGrace = 5 * time.Minute

// viewer is who is looking, with the permissions that change what they see.
type viewer struct {
	actor     profiles.Actor
	pep       bool // research.pep
	sensitive bool // profiles.view_sensitive
	docs      map[uuid.UUID]docAccess
	db        *gorm.DB
}

type docAccess struct {
	ok    bool
	title string
}

func (s *Service) newViewer(db *gorm.DB, actor profiles.Actor) *viewer {
	return &viewer{
		actor: actor, pep: s.allowed(db, actor.UserID, PermPEP), sensitive: s.allowed(db, actor.UserID, profiles.PermViewSensitive),
		docs: map[uuid.UUID]docAccess{}, db: db,
	}
}

// canOpen reports whether the viewer may open a document of the tenant.
func (v *viewer) canOpen(id uuid.UUID) bool { return v.doc(id).ok }

func (v *viewer) doc(id uuid.UUID) docAccess {
	if d, seen := v.docs[id]; seen {
		return d
	}
	d := docAccess{}
	u := v.actor.User
	if u != nil && u.TenantID == v.actor.TenantID && v.db != nil {
		var doc models.Document
		if clean(v.db).Where("tenant_id = ? AND id = ? AND status <> ?", v.actor.TenantID, id, "deleted").Take(&doc).Error == nil &&
			services.CanAccessDocument(clean(v.db), u, &doc) {
			d = docAccess{ok: true, title: doc.Title}
		}
	}
	v.docs[id] = d
	return d
}

// mask hides contact details from a viewer without profiles.view_sensitive.
func (v *viewer) mask(s string) string {
	if v.sensitive {
		return s
	}
	return profiles.MaskContactDetails(s)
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

// ---- report state and status ----

// reportState is a report with what its status is derived from.
type reportState struct {
	rep       models.ResearchReport
	secs      map[string]models.ResearchSection
	runs      map[uuid.UUID]models.AgentRun
	findings  int64
	proposals int64
	brief     *models.ResearchBrief
}

func (s *Service) loadState(db *gorm.DB, rep *models.ResearchReport) (*reportState, error) {
	st := &reportState{rep: *rep, secs: map[string]models.ResearchSection{}, runs: map[uuid.UUID]models.AgentRun{}}
	var secs []models.ResearchSection
	if err := clean(db).Where("tenant_id = ? AND report_id = ?", rep.TenantID, rep.ID).Find(&secs).Error; err != nil {
		return nil, err
	}
	ids := []uuid.UUID{}
	for _, sec := range secs {
		st.secs[sec.Key] = sec
		if sec.RunID != nil {
			ids = append(ids, *sec.RunID)
		}
	}
	if len(ids) > 0 {
		var runs []models.AgentRun
		if err := clean(db).Select("id", "agent", "status", "stop_reason", "input", "cost_micro", "finished_at", "started_by", "spent", "reason", "created_at", "started_at").
			Where("tenant_id = ? AND id IN ?", rep.TenantID, ids).Find(&runs).Error; err != nil {
			return nil, err
		}
		for _, r := range runs {
			st.runs[r.ID] = r
		}
		if err := clean(db).Model(&models.Proposal{}).Where("tenant_id = ? AND run_id IN ?", rep.TenantID, ids).Count(&st.proposals).Error; err != nil {
			return nil, err
		}
	}
	if err := clean(db).Model(&models.ResearchFinding{}).Where("tenant_id = ? AND report_id = ?", rep.TenantID, rep.ID).Count(&st.findings).Error; err != nil {
		return nil, err
	}
	var b models.ResearchBrief
	err := clean(db).Where("tenant_id = ? AND report_id = ?", rep.TenantID, rep.ID).Take(&b).Error
	switch {
	case err == nil:
		st.brief = &b
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}
	return st, nil
}

// run returns the section's run, if it has one.
func (st *reportState) run(key string) (models.AgentRun, bool) {
	sec, ok := st.secs[key]
	if !ok || sec.RunID == nil {
		return models.AgentRun{}, false
	}
	r, ok := st.runs[*sec.RunID]
	return r, ok
}

// sectionStatus derives a section's status and message.
func (st *reportState) sectionStatus(key string) (string, string) {
	sec, ok := st.secs[key]
	if !ok {
		return SectionSkipped, "This section was not part of this research."
	}
	if sec.RunID == nil {
		if sec.Status != "" {
			if sec.Status == ReportCancelled {
				return SectionCancelled, sec.Message
			}
			return sec.Status, sec.Message
		}
		return SectionWaiting, ""
	}
	r, ok := st.runs[*sec.RunID]
	if !ok {
		return SectionFailed, "This section could not be found."
	}
	status := agents.RunStatus(r.Status)
	switch status {
	case agents.RunQueued:
		return SectionWaiting, ""
	case agents.RunRunning, agents.RunWaiting:
		return SectionRunning, ""
	case agents.RunCancelled:
		return SectionCancelled, "This section was cancelled."
	}
	if key == SectionBrief && st.brief == nil && status != agents.RunFailed {
		return SectionFailed, "The summary could not be written."
	}
	switch status {
	case agents.RunSucceeded:
		return SectionDone, ""
	case agents.RunReduced:
		return SectionPartial, sectionMessage(status, r.StopReason)
	}
	return SectionFailed, sectionMessage(status, r.StopReason)
}

// usable reports whether the report has anything to show.
func (st *reportState) usable() bool {
	return st.findings > 0 || st.proposals > 0 || st.brief != nil
}

// status derives the report status from its sections.
func (st *reportState) status() string {
	webDone := true
	briefOK := false
	for _, sp := range sectionSpecs {
		status, _ := st.sectionStatus(sp.key)
		switch status {
		case SectionWaiting, SectionRunning:
			return ReportRunning
		}
		if sp.key == SectionBrief {
			briefOK = status == SectionDone || (status == SectionSkipped && !st.usable())
		} else if status != SectionDone {
			webDone = false
		}
	}
	switch {
	case st.rep.CancelledBy != nil:
		return ReportCancelled
	case webDone && briefOK:
		return ReportSucceeded
	case st.usable():
		return ReportReduced
	}
	return ReportFailed
}

// reportMessage is the plain-English outcome of a finished report.
func (st *reportState) message(status string) string {
	switch status {
	case ReportSucceeded:
		if !st.usable() {
			return "Research finished. Nothing was found about this company."
		}
		return "Research finished."
	case ReportReduced:
		return "Research finished, but some sections stopped early or failed. What was found is shown."
	case ReportFailed:
		return "Research did not find anything usable. You can start it again."
	case ReportCancelled:
		return "Research was cancelled. What was found before is kept."
	}
	return ""
}

// sectionMessage explains a section that stopped early or failed.
func sectionMessage(status agents.RunStatus, stop string) string {
	if status == agents.RunReduced {
		switch stop {
		case agents.StopBudgetCost:
			return "Stopped early at its spending limit. What it found is kept."
		case agents.StopBudgetWall:
			return "Stopped early at its time limit. What it found is kept."
		case agents.StopProviderUnavailable:
			return "Stopped early because the AI service was unavailable for too long. What it found is kept."
		}
		return "Stopped early at its step limit. What it found is kept."
	}
	switch stop {
	case agents.StopForbidden:
		return "Stopped because the person who started research no longer has permission."
	case agents.StopRefusal:
		return "The AI declined this part of the research."
	case agents.StopNotConfigured:
		return "Research is not set up on this server."
	case agents.StopStuck:
		return "Stopped because the server was interrupted too many times."
	case agents.StopProviderUnavailable:
		return "The AI service was unavailable for too long."
	case agents.StopBudgetCost, agents.StopBudgetTurns, agents.StopBudgetToolCalls, agents.StopBudgetTokens, agents.StopBudgetWall:
		return "Reached its limits before it found anything."
	}
	return "This section failed."
}

// refreshReport settles a RUNNING report: it fails web sections whose start
// was lost, starts the brief when every web section has ended and the brief
// was never started (recovery when the process died inside OnFinish), and
// stores the status once it is final. A report never stays RUNNING once its
// runs have ended.
func (s *Service) refreshReport(ctx context.Context, db *gorm.DB, rep *models.ResearchReport) error {
	if rep.Status != ReportRunning {
		return nil
	}
	st, err := s.loadState(db, rep)
	if err != nil {
		return err
	}
	if s.now().Sub(rep.CreatedAt) > startGrace {
		lost := false
		for _, sp := range webSections() {
			if sec, ok := st.secs[sp.key]; ok && sec.RunID == nil && sec.Status == "" {
				if err := clean(db).Model(&models.ResearchSection{}).Where("tenant_id = ? AND id = ? AND run_id IS NULL", rep.TenantID, sec.ID).
					Updates(map[string]any{"status": SectionFailed, "message": "This section could not be started."}).Error; err != nil {
					return err
				}
				lost = true
			}
		}
		if lost {
			if st, err = s.loadState(db, rep); err != nil {
				return err
			}
		}
	}
	if brief, ok := st.secs[SectionBrief]; ok && brief.RunID == nil && brief.Status == "" {
		ended := true
		for _, sp := range webSections() {
			if status, _ := st.sectionStatus(sp.key); status == SectionWaiting || status == SectionRunning {
				ended = false
			}
		}
		if ended {
			if err := s.maybeStartBrief(ctx, db, rep.TenantID, rep.ID); err != nil {
				return err
			}
			if st, err = s.loadState(db, rep); err != nil {
				return err
			}
		}
	}
	status := st.status()
	if status == ReportRunning {
		return nil
	}
	now := s.now()
	res := clean(db).Model(&models.ResearchReport{}).Where("tenant_id = ? AND id = ? AND status = ?", rep.TenantID, rep.ID, ReportRunning).
		Updates(map[string]any{"status": status, "finished_at": now})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		rep.Status, rep.FinishedAt = status, &now
		return nil
	}
	fresh, err := loadReport(db, rep.TenantID, rep.ID)
	if err != nil {
		return err
	}
	*rep = *fresh
	return nil
}

// refreshCompany settles every RUNNING report of a company.
func (s *Service) refreshCompany(ctx context.Context, db *gorm.DB, tenantID string, companyID uuid.UUID) error {
	var reps []models.ResearchReport
	if err := clean(db).Where("tenant_id = ? AND company_id = ? AND status = ?", tenantID, companyID, ReportRunning).Find(&reps).Error; err != nil {
		return err
	}
	for i := range reps {
		if err := s.refreshReport(ctx, db, &reps[i]); err != nil {
			return err
		}
	}
	return nil
}

// ---- views ----

// userNames maps user ids of the tenant to their names.
func userNames(db *gorm.DB, tenantID string, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var people []models.User
	if err := clean(db).Select("id", "first_name", "last_name").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&people).Error; err != nil {
		return nil, err
	}
	for _, u := range people {
		out[u.ID] = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	return out, nil
}

// summaries builds the history list. Costs come from the section runs.
func (s *Service) summaries(db *gorm.DB, tenantID string, reps []models.ResearchReport) ([]ReportSummary, error) {
	out := make([]ReportSummary, 0, len(reps))
	if len(reps) == 0 {
		return out, nil
	}
	ids, users := []uuid.UUID{}, []uuid.UUID{}
	for _, r := range reps {
		ids = append(ids, r.ID)
		users = append(users, r.StartedBy)
	}
	type costRow struct {
		ReportID uuid.UUID
		N        int64
	}
	var costs []costRow
	if err := clean(db).Raw(`SELECT s.report_id, COALESCE(SUM(r.cost_micro), 0) AS n FROM research_sections s
		JOIN agent_runs r ON r.id = s.run_id AND r.tenant_id = s.tenant_id
		WHERE s.tenant_id = ? AND r.tenant_id = ? AND s.report_id IN ? AND s.deleted_at IS NULL GROUP BY s.report_id`, tenantID, tenantID, ids).
		Scan(&costs).Error; err != nil {
		return nil, err
	}
	byReport := map[uuid.UUID]int64{}
	for _, c := range costs {
		byReport[c.ReportID] = c.N
	}
	names, err := userNames(db, tenantID, users)
	if err != nil {
		return nil, err
	}
	for _, r := range reps {
		out = append(out, ReportSummary{
			ID: r.ID, Status: r.Status, Reason: r.Reason, Trigger: r.Trigger, StartedByName: names[r.StartedBy],
			CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt, CostMicroUSD: byReport[r.ID],
		})
	}
	return out, nil
}

// runStepInfo is what the report view reads from a section run's steps.
type runStepInfo struct {
	pep      bool
	searched []string
}

// stepInfo reads the searches and PEP use of the given runs.
func stepInfo(db *gorm.DB, tenantID string, runIDs []uuid.UUID) (map[uuid.UUID]*runStepInfo, error) {
	out := map[uuid.UUID]*runStepInfo{}
	for _, id := range runIDs {
		out[id] = &runStepInfo{searched: []string{}}
	}
	if len(runIDs) == 0 {
		return out, nil
	}
	var rows []models.AgentStep
	if err := clean(db).Select("run_id", "kind", "name", "request", "seq").
		Where("tenant_id = ? AND run_id IN ? AND ((kind = ? AND name = ?) OR (kind = ? AND name = ?))", tenantID, runIDs, storedServerTool, "web_search", storedTool, ToolPEP).
		Order("seq ASC").Limit(maxLogSteps).Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		info := out[r.RunID]
		if info == nil {
			continue
		}
		if r.Kind == storedTool {
			info.pep = true
			continue
		}
		var in struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal([]byte(r.Request), &in)
		q := clipRunes(oneLine(in.Query), 150)
		k := r.RunID.String() + "|" + strings.ToLower(q)
		if q == "" || seen[k] {
			continue
		}
		seen[k] = true
		info.searched = append(info.searched, q)
	}
	return out, nil
}

// reportView builds a report as the viewer may see it.
func (s *Service) reportView(db *gorm.DB, v *viewer, rep *models.ResearchReport) (*Report, error) {
	st, err := s.loadState(db, rep)
	if err != nil {
		return nil, err
	}
	sums, err := s.summaries(db, rep.TenantID, []models.ResearchReport{*rep})
	if err != nil {
		return nil, err
	}
	status := rep.Status
	if status == ReportRunning {
		status = st.status() // settled on the next refresh; shown now
	}
	sums[0].Status = status
	out := &Report{
		ReportSummary: sums[0], Focus: rep.Focus, Message: st.message(status), Sections: []Section{},
		CanCancel: status == ReportRunning && rep.CancelledBy == nil && mayCancel(v.actor, rep.StartedBy),
	}

	runIDs := []uuid.UUID{}
	for _, r := range st.runs {
		runIDs = append(runIDs, r.ID)
	}
	info, err := stepInfo(db, rep.TenantID, runIDs)
	if err != nil {
		return nil, err
	}
	var rows []models.ResearchFinding
	if err := clean(db).Where("tenant_id = ? AND report_id = ?", rep.TenantID, rep.ID).Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	bySection := map[string][]Finding{}
	for _, f := range rows {
		if fv, ok := findingView(f, v); ok {
			bySection[f.Section] = append(bySection[f.Section], fv)
		}
	}

	for _, sp := range sectionSpecs {
		sec := Section{Key: sp.key, Title: sp.title, Findings: []Finding{}, Searched: []string{}}
		sec.Status, sec.Message = st.sectionStatus(sp.key)
		row := st.secs[sp.key]
		r, haveRun := st.run(sp.key)
		if haveRun {
			sec.RunID = r.ID.String()
		}
		pepRun := haveRun && info[r.ID] != nil && info[r.ID].pep
		if sp.key == SectionBrief {
			if (rep.Sensitive || (st.brief != nil && st.brief.Sensitive)) && !v.sensitive {
				sec.Hidden = true
				out.Sections = append(out.Sections, sec)
				continue
			}
			if st.brief != nil {
				sec.Brief = briefView(st.brief, v)
			}
		} else {
			if f := bySection[sp.key]; f != nil {
				sec.Findings = f
			}
			if haveRun && info[r.ID] != nil && (!pepRun || v.pep) {
				sec.Searched = info[r.ID].searched
			}
		}
		if !pepRun || v.pep {
			sec.Summary = v.mask(row.Summary)
		}
		out.Sections = append(out.Sections, sec)
	}
	return out, nil
}

// findingView converts a finding. A finding that cites a document the viewer
// may not open is left out, as the proposals inbox does.
func findingView(f models.ResearchFinding, v *viewer) (Finding, bool) {
	var ev []proposals.Evidence
	_ = json.Unmarshal([]byte(f.Evidence), &ev)
	for _, e := range ev {
		if e.Kind == proposals.EvidenceDocument && (e.DocumentID == nil || !v.canOpen(*e.DocumentID)) {
			return Finding{}, false
		}
	}
	out := Finding{ID: f.ID, Title: v.mask(f.Title), Detail: v.mask(f.Detail), Tone: f.Tone, Verified: f.Verified, Sources: sourcesFor(f.Evidence, v)}
	if f.OccurredOn != nil {
		d := f.OccurredOn.Format("2006-01-02")
		out.OccurredOn = &d
	}
	return out, true
}

func briefView(b *models.ResearchBrief, v *viewer) *Brief {
	steps := []string{}
	_ = json.Unmarshal([]byte(b.NextSteps), &steps)
	for i := range steps {
		steps[i] = v.mask(steps[i])
	}
	return &Brief{
		Overview: v.mask(b.Overview), Fit: v.mask(b.Fit), Connections: v.mask(b.Connections), Opening: v.mask(b.Opening),
		NextSteps: steps, Assumptions: v.mask(b.Assumptions),
	}
}

// Overview builds the research tab of a company. Reading it settles reports
// whose runs have ended (see refreshReport).
func (s *Service) Overview(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) (*Overview, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	if _, err := liveCompany(db, actor.TenantID, companyID); err != nil {
		return nil, err
	}
	if err := s.refreshCompany(ctx, db, actor.TenantID, companyID); err != nil {
		return nil, err
	}
	v := s.newViewer(db, actor)
	out := &Overview{History: []ReportSummary{}, Spend: Spend{PeriodDays: PeriodDays, CapMicroUSD: s.cfg.CompanyCapMicroUSD}}
	out.Available, out.UnavailableReason = s.Availability(actor.TenantID)

	var reps []models.ResearchReport
	if err := clean(db).Where("tenant_id = ? AND company_id = ?", actor.TenantID, companyID).
		Order("created_at DESC, id DESC").Limit(maxHistory + 1).Find(&reps).Error; err != nil {
		return nil, err
	}
	running := false
	if len(reps) > 0 {
		rep, err := s.reportView(db, v, &reps[0])
		if err != nil {
			return nil, err
		}
		out.Report = rep
		running = rep.Status == ReportRunning
		hist, err := s.summaries(db, actor.TenantID, reps[1:])
		if err != nil {
			return nil, err
		}
		out.History = hist
	}

	spent, err := s.CompanySpend(db, actor.TenantID, companyID)
	if err != nil {
		return nil, err
	}
	out.Spend.SpentMicroUSD = spent

	switch {
	case !out.Available:
		out.StartBlockedReason = out.UnavailableReason
	case !s.allowed(db, actor.UserID, profiles.PermManage):
		out.StartBlockedReason = "You need permission to manage profiles to start research."
	case running:
		out.StartBlockedReason = "Research is already running for this company."
	case s.remaining(spent) < minReportMicroUSD:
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

// GetReport returns one report as the viewer may see it.
func (s *Service) GetReport(ctx context.Context, db *gorm.DB, actor profiles.Actor, reportID uuid.UUID) (*Report, error) {
	if !actorOK(actor) {
		return nil, ErrNotFound
	}
	rep, err := loadReport(db, actor.TenantID, reportID)
	if err != nil {
		return nil, err
	}
	if err := s.refreshReport(ctx, db, rep); err != nil {
		return nil, err
	}
	return s.ReportView(db, actor, rep)
}

// ReportView converts one report for the viewer.
func (s *Service) ReportView(db *gorm.DB, actor profiles.Actor, rep *models.ResearchReport) (*Report, error) {
	return s.reportView(db, s.newViewer(db, actor), rep)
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
	if v.sensitive {
		types = append(types, TypeNote, TypeContact)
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
