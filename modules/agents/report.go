package agents

// report.go (R5): read-only AI cost views over the call ledger (ai_calls) and
// agent_runs. Every query is scoped to one tenant. Money is in micro USD
// (1 USD = 1,000,000 micro USD).
//
// Period totals come from ledger rows whose time falls in [From, To), so the
// per feature and per tenant figures add up. A call belongs to a run only when
// its ledger row carries the run id, and to a company only when that run's
// subject is a company account (subject_kind ACCOUNT). Nothing else links a
// call to a company, so no other attribution is made.

import (
	"errors"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// reportSubjectCompany is the agent_runs.subject_kind of a run about a company.
const reportSubjectCompany = "ACCOUNT"

// ErrReportTenant is returned when a report has no usable tenant.
var ErrReportTenant = errors.New("a cost report needs a tenant")

// ReportQuery selects a period and a page. The HTTP layer applies the limits.
type ReportQuery struct {
	From   time.Time // inclusive
	To     time.Time // exclusive
	Limit  int
	Offset int
}

// ReportTotals sums ledger rows.
type ReportTotals struct {
	Calls            int64 `json:"calls" gorm:"column:calls"`
	FailedCalls      int64 `json:"failed_calls" gorm:"column:failed_calls"`
	InputTokens      int64 `json:"input_tokens" gorm:"column:input_tokens"` // without cached tokens
	OutputTokens     int64 `json:"output_tokens" gorm:"column:output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens" gorm:"column:cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens" gorm:"column:cache_write_tokens"`
	WebSearches      int64 `json:"web_searches" gorm:"column:web_searches"`
	WebFetches       int64 `json:"web_fetches" gorm:"column:web_fetches"`
	CostMicroUSD     int64 `json:"cost_micro_usd" gorm:"column:cost_micro_usd"`
}

// ReportRunCost is the cost of one agent run. The run's input, reason and
// starting user are not part of a cost view.
type ReportRunCost struct {
	RunID       uuid.UUID  `json:"run_id" gorm:"column:run_id"`
	RunFound    bool       `json:"run_found" gorm:"column:run_found"` // false: ledger rows name a run that is not stored
	Agent       string     `json:"agent" gorm:"column:agent"`
	Feature     string     `json:"feature" gorm:"column:feature"`
	Status      string     `json:"status" gorm:"column:status"`
	StopReason  string     `json:"stop_reason" gorm:"column:stop_reason"`
	SubjectKind string     `json:"subject_kind" gorm:"column:subject_kind"`
	SubjectID   *uuid.UUID `json:"subject_id" gorm:"column:subject_id"`
	StartedAt   *time.Time `json:"started_at" gorm:"column:started_at"`
	FinishedAt  *time.Time `json:"finished_at" gorm:"column:finished_at"`
	// RunRecordedCostMicroUSD is the runner's own tally for the whole run
	// (agent_runs.cost_micro), whatever the period.
	RunRecordedCostMicroUSD int64 `json:"run_recorded_cost_micro_usd" gorm:"column:run_recorded_cost_micro_usd"`
	ReportTotals
}

// ReportModelCost is what one model cost within a run.
type ReportModelCost struct {
	Model string `json:"model" gorm:"column:model"`
	ReportTotals
}

// ReportRunDetail is one run over its whole life.
type ReportRunDetail struct {
	ReportRunCost
	Models []ReportModelCost `json:"models" gorm:"-"`
}

// ReportCompanyCost is the cost of the runs about one company account.
type ReportCompanyCost struct {
	CompanyID    uuid.UUID `json:"company_id" gorm:"column:company_id"`
	CompanyFound bool      `json:"company_found" gorm:"column:company_found"`
	CompanyName  string    `json:"company_name" gorm:"column:company_name"`
	// MergedIntoCompanyID is set when this company was later merged. Its costs
	// stay under the id the runs recorded.
	MergedIntoCompanyID *uuid.UUID `json:"merged_into_company_id" gorm:"column:merged_into_company_id"`
	Runs                int64      `json:"runs" gorm:"column:runs"`
	ReportTotals
}

// ReportFeatureCost is the cost of one ledger feature.
type ReportFeatureCost struct {
	Feature string `json:"feature" gorm:"column:feature"`
	Runs    int64  `json:"runs" gorm:"column:runs"` // distinct agent runs among the calls
	ReportTotals
}

// ReportTenantCost is the whole tenant's cost.
type ReportTenantCost struct {
	Runs int64 `json:"runs" gorm:"column:runs"`
	ReportTotals
}

const reportSums = `count(c.id) AS calls,
	count(c.id) FILTER (WHERE COALESCE(c.error_kind, '') <> '') AS failed_calls,
	COALESCE(sum(c.input_tokens), 0)::bigint AS input_tokens,
	COALESCE(sum(c.output_tokens), 0)::bigint AS output_tokens,
	COALESCE(sum(c.cache_read_tokens), 0)::bigint AS cache_read_tokens,
	COALESCE(sum(c.cache_write_tokens), 0)::bigint AS cache_write_tokens,
	COALESCE(sum(c.web_searches), 0)::bigint AS web_searches,
	COALESCE(sum(c.web_fetches), 0)::bigint AS web_fetches,
	COALESCE(sum(c.cost_micro_usd), 0)::bigint AS cost_micro_usd`

const reportRunColumns = `COALESCE(r.agent, '') AS agent,
	COALESCE(r.feature, '') AS feature,
	COALESCE(r.status, '') AS status,
	COALESCE(r.stop_reason, '') AS stop_reason,
	COALESCE(r.subject_kind, '') AS subject_kind,
	r.subject_id AS subject_id,
	r.started_at AS started_at,
	r.finished_at AS finished_at,
	COALESCE(r.cost_micro, 0) AS run_recorded_cost_micro_usd`

// reportCompanyRun matches ledger row c to its run about a company, in the same
// tenant.
const reportCompanyRun = `r.id = c.run_id AND r.tenant_id = c.tenant_id AND r.subject_kind = ? AND r.subject_id IS NOT NULL`

// reportLedger is the tenant's ledger rows, as c.
func reportLedger(db *gorm.DB, tenantID string) (*gorm.DB, error) {
	// "system" holds calls that belong to no tenant
	if tenantID == "" || tenantID == "system" {
		return nil, ErrReportTenant
	}
	return db.Session(&gorm.Session{NewDB: true}).Table("ai_calls AS c").
		Where("c.tenant_id = ? AND c.deleted_at IS NULL", tenantID), nil
}

// reportPeriod is reportLedger limited to q's period. The result may be reused
// for several queries.
func reportPeriod(db *gorm.DB, tenantID string, q ReportQuery) (*gorm.DB, error) {
	base, err := reportLedger(db, tenantID)
	if err != nil {
		return nil, err
	}
	return base.Where("c.at >= ? AND c.at < ?", q.From, q.To).Session(&gorm.Session{}), nil
}

// ReportRuns lists the runs with model calls in the period, latest call first,
// and the number of such runs. The totals of each row cover the period only.
func ReportRuns(db *gorm.DB, tenantID string, q ReportQuery) ([]ReportRunCost, int64, error) {
	base, err := reportPeriod(db, tenantID, q)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := base.Select("count(DISTINCT c.run_id)").Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []ReportRunCost{}
	err = base.Joins("LEFT JOIN agent_runs r ON r.id = c.run_id AND r.tenant_id = c.tenant_id").
		Where("c.run_id IS NOT NULL").
		Select("c.run_id AS run_id, r.id IS NOT NULL AS run_found, " + reportRunColumns + ", " + reportSums).
		Group("c.run_id, r.id").
		Order("max(c.at) DESC, c.run_id").
		Limit(q.Limit).Offset(q.Offset).
		Scan(&rows).Error
	return rows, total, err
}

// ReportRun returns one run's cost over its whole life, with a breakdown by
// model. ErrRunNotFound covers a run of another tenant.
func ReportRun(db *gorm.DB, tenantID string, runID uuid.UUID) (*ReportRunDetail, error) {
	base, err := reportLedger(db, tenantID)
	if err != nil {
		return nil, err
	}
	var run models.AgentRun
	err = db.Session(&gorm.Session{NewDB: true}).
		Where("tenant_id = ? AND id = ?", tenantID, runID).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRunNotFound
	}
	if err != nil {
		return nil, err
	}
	calls := base.Where("c.run_id = ?", runID).Session(&gorm.Session{})
	out := &ReportRunDetail{
		ReportRunCost: ReportRunCost{
			RunID: run.ID, RunFound: true, Agent: run.Agent, Feature: run.Feature, Status: run.Status,
			StopReason: run.StopReason, SubjectKind: run.SubjectKind, SubjectID: run.SubjectID,
			StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, RunRecordedCostMicroUSD: run.CostMicro,
		},
		Models: []ReportModelCost{},
	}
	if err := calls.Select(reportSums).Scan(&out.ReportTotals).Error; err != nil {
		return nil, err
	}
	err = calls.Select("COALESCE(c.model, '') AS model, " + reportSums).
		Group("COALESCE(c.model, '')").
		Order("cost_micro_usd DESC, model").
		Scan(&out.Models).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReportCompanies lists cost per company account, most expensive first, the
// number of companies, and the totals of the calls in the period that cannot be
// attributed to a company (no run, or a run that is not about a company).
func ReportCompanies(db *gorm.DB, tenantID string, q ReportQuery) ([]ReportCompanyCost, int64, ReportTotals, error) {
	var other ReportTotals
	base, err := reportPeriod(db, tenantID, q)
	if err != nil {
		return nil, 0, other, err
	}
	join := "JOIN agent_runs r ON " + reportCompanyRun
	var total int64
	if err := base.Joins(join, reportSubjectCompany).Select("count(DISTINCT r.subject_id)").Scan(&total).Error; err != nil {
		return nil, 0, other, err
	}
	rows := []ReportCompanyCost{}
	err = base.Joins(join, reportSubjectCompany).
		Joins("LEFT JOIN accounts a ON a.id = r.subject_id AND a.tenant_id = c.tenant_id").
		Select("r.subject_id AS company_id, a.id IS NOT NULL AS company_found, COALESCE(a.name, '') AS company_name, " +
			"a.merged_into_id AS merged_into_company_id, count(DISTINCT c.run_id) AS runs, " + reportSums).
		Group("r.subject_id, a.id").
		Order("cost_micro_usd DESC, r.subject_id").
		Limit(q.Limit).Offset(q.Offset).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, other, err
	}
	err = base.Where("NOT EXISTS (SELECT 1 FROM agent_runs r WHERE "+reportCompanyRun+")", reportSubjectCompany).
		Select(reportSums).Scan(&other).Error
	return rows, total, other, err
}

// ReportFeatures lists cost per ledger feature, most expensive first, and the
// number of features.
func ReportFeatures(db *gorm.DB, tenantID string, q ReportQuery) ([]ReportFeatureCost, int64, error) {
	base, err := reportPeriod(db, tenantID, q)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := base.Select("count(DISTINCT COALESCE(c.feature, ''))").Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []ReportFeatureCost{}
	err = base.Select("COALESCE(c.feature, '') AS feature, count(DISTINCT c.run_id) AS runs, " + reportSums).
		Group("COALESCE(c.feature, '')").
		Order("cost_micro_usd DESC, feature").
		Limit(q.Limit).Offset(q.Offset).
		Scan(&rows).Error
	return rows, total, err
}

// ReportTenant returns the tenant's totals for the period.
func ReportTenant(db *gorm.DB, tenantID string, q ReportQuery) (ReportTenantCost, error) {
	var out ReportTenantCost
	base, err := reportPeriod(db, tenantID, q)
	if err != nil {
		return out, err
	}
	err = base.Select("count(DISTINCT c.run_id) AS runs, " + reportSums).Scan(&out).Error
	return out, err
}
