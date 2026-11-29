// Package research is ResearchIQ, the first agent: it researches one company
// on the web and in the company's documents, within hard limits, and turns
// what it finds into proposals that a person edits, approves or denies.
//
// Only approval writes anything. The approval hooks in this package write
// through profiles with source RESEARCH and record approved facts as lead
// signals with origin RESEARCH.
//
// The AI's confidence is advisory. No code in this package reads it to decide
// anything; it is only stored and shown.
//
// Ownership (Wave 4): S1.
package research

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Names and codes.
const (
	AgentName = "research.company"
	Feature   = "research"

	// PermPEP is needed to review politically exposed person matches and to see
	// any trace of them in run logs.
	PermPEP = "research.pep"

	// Proposal types.
	TypeField  = "research.field"
	TypePerson = "research.person"
	TypeSignal = "research.signal"
	TypePEP    = "research.pep"
	// TypeNote suggests background or reputation notes. Those fields are
	// sensitive on the company record, so only people who may see them there
	// may see or decide the suggestion.
	TypeNote = "research.note"

	// Propose tool names.
	ToolField  = "propose_company_field"
	ToolPerson = "propose_person"
	ToolSignal = "propose_signal"
	ToolPEP    = "propose_pep_match"
	ToolNote   = "propose_company_note"

	// Run triggers.
	TriggerManual         = "MANUAL"
	TriggerCompanyCreated = "COMPANY_CREATED"

	// SubjectAccount is the subject kind of every research run and proposal.
	SubjectAccount = "ACCOUNT"

	// PeriodDays is the window of the per-company spending cap.
	PeriodDays = 30

	// maxTextRunes bounds reason and focus.
	maxTextRunes = 500

	// minRunMicroUSD: below this much left under the company cap, a new run
	// would stop after its first turn, so it is not started.
	minRunMicroUSD int64 = 20_000
)

// Errors returned by the service. The handler maps them to HTTP statuses.
var (
	ErrUnavailable    = errors.New("research is not available")
	ErrForbidden      = errors.New("you do not have permission to do this")
	ErrNotFound       = errors.New("not found")
	ErrAlreadyRunning = errors.New("research is already running for this company")
	ErrSpendCap       = errors.New("this company has reached its research spending limit for the last 30 days")
	ErrInvalid        = errors.New("invalid request")
	ErrFinished       = errors.New("this research run has already finished")
)

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Config holds the research settings.
type Config struct {
	// AutoOnCreate starts research when a user creates a company through the
	// profiles API (RESEARCH_AUTO_ON_CREATE).
	AutoOnCreate bool
	// RunCapMicroUSD is the most one run may spend (RESEARCH_RUN_CAP_USD).
	RunCapMicroUSD int64
	// CompanyCapMicroUSD is the most research may spend on one company in
	// PeriodDays days (RESEARCH_COMPANY_CAP_USD).
	CompanyCapMicroUSD int64
}

// DefaultConfig is the contract's defaults: auto start on, 1.50 USD per run,
// 5.00 USD per company in 30 days.
func DefaultConfig() Config {
	return Config{AutoOnCreate: true, RunCapMicroUSD: 1_500_000, CompanyCapMicroUSD: 5_000_000}
}

// ConfigFromEnv reads RESEARCH_AUTO_ON_CREATE, RESEARCH_RUN_CAP_USD and
// RESEARCH_COMPANY_CAP_USD. Unset values take the defaults. A value that
// cannot be read is an error, so a typo never removes a limit.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()
	if v := strings.TrimSpace(getenv("RESEARCH_AUTO_ON_CREATE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return cfg, fmt.Errorf("research: RESEARCH_AUTO_ON_CREATE must be true or false")
		}
		cfg.AutoOnCreate = b
	}
	for _, s := range []struct {
		name string
		dst  *int64
	}{{"RESEARCH_RUN_CAP_USD", &cfg.RunCapMicroUSD}, {"RESEARCH_COMPANY_CAP_USD", &cfg.CompanyCapMicroUSD}} {
		v := strings.TrimSpace(getenv(s.name))
		if v == "" {
			continue
		}
		n, err := usdToMicro(v)
		if err != nil {
			return cfg, fmt.Errorf("research: %s: %w", s.name, err)
		}
		*s.dst = n
	}
	return cfg, nil
}

func usdToMicro(v string) (int64, error) {
	f, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errors.New("must be an amount in US dollars such as 1.50")
	}
	if f <= 0 {
		return 0, errors.New("must be more than zero")
	}
	if f > 1000 {
		return 0, errors.New("must be at most 1000")
	}
	return int64(math.Round(f * 1_000_000)), nil
}

// Service is ResearchIQ. Build it with New, call Register once at startup
// (after tools.Register), and serve it with NewHandler.
type Service struct {
	cfg    Config
	engine *agents.Engine
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Log receives background errors (auto start); nil means slog.Default().
	Log *slog.Logger

	hasDocs bool // the document read tools are registered
}

// New returns the research service on the agent engine. engine.Proposals and
// engine.HasPermission must be set.
func New(cfg Config, engine *agents.Engine) *Service {
	return &Service{cfg: cfg, engine: engine}
}

// Config returns the settings in use.
func (s *Service) Config() Config { return s.cfg }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// clean returns a session without clauses carried over from a tenant-scoped
// request session. Every query names its tenant explicitly.
func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// Availability says whether research can run for the tenant, and why not.
func (s *Service) Availability(tenantID string) (bool, string) {
	if s == nil || s.engine == nil || s.engine.LLM == nil || !s.engine.LLM.Configured() {
		return false, "Research is not set up on this server."
	}
	if s.engine.Registry == nil {
		return false, "Research is not set up on this server."
	}
	if _, ok := s.engine.Registry.Agent(AgentName); !ok {
		return false, "Research is not set up on this server."
	}
	if _, err := uuid.Parse(tenantID); err != nil {
		return false, "Research is not available for this organisation yet."
	}
	return true, ""
}

// allowed checks a permission code for a user. With no checker it fails closed.
func (s *Service) allowed(db *gorm.DB, userID uuid.UUID, code string) bool {
	if s.engine == nil || s.engine.HasPermission == nil || userID == uuid.Nil {
		return false
	}
	ok, err := s.engine.HasPermission(clean(db), userID, code)
	if err != nil {
		s.log().Error("research: permission check failed", "code", code, "error", err)
		return false
	}
	return ok
}

// readTools are the registered read tools the agent uses. Contact details are
// never returned by any of them.
func readTools(withDocs bool) []string {
	out := []string{tools.NameGetCompany, tools.NameListPeople, tools.NameMatchPerson}
	if withDocs {
		out = append(out, tools.DocumentToolNames...)
	}
	return out
}

// actorOK is a complete actor in one tenant.
func actorOK(a profiles.Actor) bool {
	return a.UserID != uuid.Nil && strings.TrimSpace(a.TenantID) != "" && (a.User == nil || a.User.TenantID == a.TenantID)
}
