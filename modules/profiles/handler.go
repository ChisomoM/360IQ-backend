package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"backend/models"
	"backend/pkg/response"
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Handler serves the /profiles endpoints. Permissions are enforced by route
// middleware (profiles.view / manage / merge); view_sensitive is checked here
// and only decides whether values are masked.
type Handler struct {
	// OnCompanyCreated, when set, is called after CreateCompany really created
	// a company (not when it matched an existing one or found possible
	// duplicates). It must return quickly; a panic in it is recovered so the
	// create request still succeeds. ResearchIQ uses it to start research.
	OnCompanyCreated func(ctx context.Context, db *gorm.DB, actor Actor, companyID uuid.UUID)
}

// companyCreated calls the OnCompanyCreated hook without letting it fail the request.
func (h *Handler) companyCreated(c echo.Context, db *gorm.DB, actor Actor, id uuid.UUID) {
	if h.OnCompanyCreated == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			c.Logger().Errorf("profiles: company created hook panicked")
		}
	}()
	h.OnCompanyCreated(c.Request().Context(), db, actor, id)
}

// Duplicate checks are limited per user: a loop of checks is how someone would
// probe for names, emails or phone numbers.
const (
	dupCheckLimit  = 30
	dupCheckWindow = time.Minute
)

var dupChecks = struct {
	sync.Mutex
	at map[uuid.UUID][]time.Time
}{at: map[uuid.UUID][]time.Time{}}

// allowDupCheck records a check and reports whether the user is within the limit.
func AllowDupCheck(user uuid.UUID, now time.Time) bool {
	dupChecks.Lock()
	defer dupChecks.Unlock()
	recent := dupChecks.at[user][:0]
	for _, t := range dupChecks.at[user] {
		if now.Sub(t) < dupCheckWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= dupCheckLimit {
		dupChecks.at[user] = recent
		return false
	}
	dupChecks.at[user] = append(recent, now)
	return true
}

// auditDupCheck records that a check ran: which kind, which parts were supplied
// and how many candidates came back. Never the values.
func auditDupCheck(db *gorm.DB, actor Actor, entity string, supplied []string, found int) {
	_ = audit(db, actor, "PROFILE_DUPLICATE_CHECK", "profiles", actor.UserID, map[string]interface{}{"entity_type": entity, "supplied": supplied, "candidates": found})
}

func supplied(pairs map[string]string) []string {
	out := []string{}
	for k, v := range pairs {
		if strings.TrimSpace(v) != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// NewHandler returns the profiles HTTP handler.
func NewHandler() *Handler { return &Handler{} }

func actorFrom(c echo.Context) (Actor, *gorm.DB, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return Actor{}, nil, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	uid, err := uuid.Parse(toString(c.Get("user_id")))
	if err != nil || user == nil {
		return Actor{}, nil, errors.New("missing user context")
	}
	return Actor{
		UserID: uid, TenantID: tenantID, User: user,
		CanSeeSensitive: services.UserHasPermission(clean(db), user, PermViewSensitive),
	}, db, nil
}

func toString(v interface{}) string {
	s, _ := v.(string)
	return s
}

// ViewerCanSeeSensitive tells other modules (such as the legacy accounts
// handlers) whether the requesting user may see unmasked values.
func ViewerCanSeeSensitive(c echo.Context) bool {
	db, ok := c.Get("db").(*gorm.DB)
	user, _ := c.Get("user").(*models.User)
	if !ok || user == nil {
		return false
	}
	return services.UserHasPermission(clean(db), user, PermViewSensitive)
}

func fail(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error(UserMessage(err)))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, ErrConflict), errors.Is(err, ErrUnsafeUndo):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	}
	c.Logger().Errorf("profiles: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

// decodeBody reads a JSON object. It does not use c.Bind, which would also copy
// path parameters such as :id into the map.
func decodeBody(c echo.Context) (map[string]interface{}, error) {
	var body map[string]interface{}
	if err := json.NewDecoder(c.Request().Body).Decode(&body); err != nil {
		return nil, err
	}
	return body, nil
}

func badRequest(c echo.Context, msg string) error {
	return c.JSON(http.StatusBadRequest, response.Error(msg))
}

func intParam(c echo.Context, name string) int {
	n, _ := strconv.Atoi(c.QueryParam(name))
	return n
}

func idParam(c echo.Context, name string) (uuid.UUID, error) { return parseID(c.Param(name)) }

func parseDate(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return dateOnly(&t), nil
		}
	}
	return nil, invalid("invalid date %q, use YYYY-MM-DD", s)
}

func optID(s *string) (*uuid.UUID, error) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, nil
	}
	id, err := parseID(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

type sourceRequest struct {
	Type       string  `json:"type"`
	Ref        string  `json:"ref"`
	Status     string  `json:"status"`
	Confidence float64 `json:"confidence"`
}

func (s *sourceRequest) toInput() SourceInput {
	if s == nil {
		return SourceInput{}
	}
	return SourceInput{Type: s.Type, Ref: s.Ref, Status: s.Status, Confidence: s.Confidence}
}

// ---- meta ----

// Meta returns enum values and the caller's profile capabilities.
func (h *Handler) Meta(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	can := func(code string) bool { return services.UserHasPermission(clean(db), actor.User, code) }
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"seniority": SeniorityValues, "buying_roles": BuyingRoleValues, "preferred_channels": PreferredChannels,
		"consent_statuses": ConsentValues, "relationship_stages": RelationshipStages, "size_bands": SizeBands,
		"interaction_kinds": manualInteractionKinds,
		"permissions": map[string]bool{
			"view": can(PermView), "manage": can(PermManage), "merge": can(PermMerge), "view_sensitive": actor.CanSeeSensitive,
			"documents_read": can("documents.read"),
		},
	}))
}

// ---- people ----

type personRequest struct {
	FirstName        string         `json:"first_name"`
	LastName         string         `json:"last_name"`
	Title            string         `json:"title"`
	Department       string         `json:"department"`
	Seniority        string         `json:"seniority"`
	BuyingRole       string         `json:"buying_role"`
	Email            string         `json:"email"`
	Phone            string         `json:"phone"`
	LinkedInURL      string         `json:"linkedin_url"`
	PreferredChannel string         `json:"preferred_channel"`
	ConsentStatus    string         `json:"consent_status"`
	Interests        []string       `json:"interests"`
	StatedNeeds      string         `json:"stated_needs"`
	Commitments      string         `json:"commitments"`
	Notes            string         `json:"notes"`
	CompanyID        *string        `json:"company_id"`
	StartDate        string         `json:"start_date"`
	ConfirmCreate    bool           `json:"confirm_create"`
	Source           *sourceRequest `json:"source"`
}

func (r personRequest) toInput() (PersonInput, error) {
	in := PersonInput{
		FirstName: r.FirstName, LastName: r.LastName, Title: r.Title, Department: r.Department, Seniority: r.Seniority,
		BuyingRole: r.BuyingRole, Email: r.Email, Phone: r.Phone, LinkedInURL: r.LinkedInURL, PreferredChannel: r.PreferredChannel,
		ConsentStatus: r.ConsentStatus, StatedNeeds: r.StatedNeeds, Commitments: r.Commitments, Notes: r.Notes, Interests: r.Interests,
	}
	var err error
	if in.CompanyID, err = optID(r.CompanyID); err != nil {
		return in, err
	}
	in.StartDate, err = parseDate(r.StartDate)
	for _, v := range append([]string{r.FirstName, r.LastName, r.Email, r.Phone, r.Notes, r.StatedNeeds, r.Commitments, r.Title}, r.Interests...) {
		if ContainsMask(v) {
			return in, invalid("masked values cannot be saved")
		}
	}
	return in, err
}

func (h *Handler) ListPeople(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	page, err := ListPeople(db, actor, PersonFilter{
		Search: c.QueryParam("search"), CompanyID: c.QueryParam("company_id"), BuyingRole: c.QueryParam("buying_role"),
		Seniority: c.QueryParam("seniority"), Consent: c.QueryParam("consent_status"), Page: intParam(c, "page"), PageSize: intParam(c, "page_size"),
	})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(page))
}

func (h *Handler) CheckPersonDuplicates(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req personRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	in, err := req.toInput()
	if err != nil {
		return fail(c, err)
	}
	if !AllowDupCheck(actor.UserID, time.Now()) {
		return c.JSON(http.StatusTooManyRequests, response.Error("Too many duplicate checks. Wait a minute and try again."))
	}
	res, err := MatchPerson(db, actor.TenantID, PersonMatchInput{FirstName: in.FirstName, LastName: in.LastName, Email: in.Email, Phone: in.Phone, CompanyID: in.CompanyID, Masked: actor.Masked()})
	if err != nil {
		return fail(c, err)
	}
	auditDupCheck(db, actor, EntityPerson, supplied(map[string]string{"name": in.FirstName + in.LastName, "email": in.Email, "phone": in.Phone}), len(res.Candidates))
	return c.JSON(http.StatusOK, response.Success(res.MaskedForViewer(actor)))
}

func (h *Handler) CreatePerson(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req personRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	in, err := req.toInput()
	if err != nil {
		return fail(c, err)
	}
	res, err := CreatePerson(db, actor, in, CreateOptions{ConfirmCreate: req.ConfirmCreate, Source: req.Source.toInput()})
	if err != nil {
		return fail(c, err)
	}
	return h.createResponse(c, actor, db, res, EntityPerson)
}

func (h *Handler) createResponse(c echo.Context, actor Actor, db *gorm.DB, res *CreateResult, entity string) error {
	body := map[string]interface{}{"outcome": res.Outcome, "match": res.Match.MaskedForViewer(actor)}
	status := http.StatusOK
	if res.Outcome != OutcomePossible {
		if entity == EntityPerson {
			p, err := GetPerson(db, actor, res.ID)
			if err != nil {
				return fail(c, err)
			}
			body["person"] = p
		} else {
			co, err := GetCompany(db, actor, res.ID)
			if err != nil {
				return fail(c, err)
			}
			body["company"] = co
		}
		if res.Outcome == OutcomeCreated {
			status = http.StatusCreated
		}
	}
	return c.JSON(status, response.Success(body))
}

func (h *Handler) GetPerson(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	p, err := GetPerson(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(p))
}

func (h *Handler) UpdatePerson(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	body, err := decodeBody(c)
	if err != nil {
		return badRequest(c, "Invalid request body")
	}
	in := UpdatePersonInput{Fields: map[string]string{}}
	for k, v := range body {
		switch k {
		case "interests":
			arr, ok := v.([]interface{})
			if !ok {
				return badRequest(c, "interests must be a list")
			}
			list := []string{}
			for _, it := range arr {
				if s, ok := it.(string); ok {
					list = append(list, s)
				}
			}
			in.Interests = &list
		case "confirm_duplicate":
			in.ConfirmDuplicate, _ = v.(bool)
		case "source":
			// source is accepted but user edits are always recorded as manual, confirmed
		default:
			s, ok := v.(string)
			if !ok {
				return badRequest(c, "invalid value for "+k)
			}
			in.Fields[k] = s
		}
	}
	if _, err := UpdatePerson(db, actor, id, in); err != nil {
		return fail(c, err)
	}
	p, err := GetPerson(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Person updated", p))
}

// ---- links ----

type linkRequest struct {
	CompanyID  string `json:"company_id"`
	Title      string `json:"title"`
	Department string `json:"department"`
	StartDate  string `json:"start_date"`
	EndDate    string `json:"end_date"`
	IsPrimary  bool   `json:"is_primary"`
}

func (h *Handler) AddLink(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	pid, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req linkRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	cid, err := parseID(req.CompanyID)
	if err != nil {
		return fail(c, invalid("company is required"))
	}
	start, err := parseDate(req.StartDate)
	if err != nil {
		return fail(c, err)
	}
	end, err := parseDate(req.EndDate)
	if err != nil {
		return fail(c, err)
	}
	if _, err := AddLink(db, actor, LinkInput{ContactID: pid, AccountID: cid, Title: req.Title, Department: req.Department, StartDate: start, EndDate: end, IsPrimary: req.IsPrimary}); err != nil {
		return fail(c, err)
	}
	links, err := PersonLinks(db, actor, pid)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusCreated, response.Success(links))
}

func (h *Handler) UpdateLink(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	lid, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var body struct {
		Title      *string `json:"title"`
		Department *string `json:"department"`
		StartDate  *string `json:"start_date"`
		EndDate    *string `json:"end_date"`
		IsPrimary  *bool   `json:"is_primary"`
	}
	if err := c.Bind(&body); err != nil {
		return badRequest(c, "Invalid request body")
	}
	in := UpdateLinkInput{Title: body.Title, Department: body.Department, IsPrimary: body.IsPrimary}
	if body.StartDate != nil {
		if in.StartDate, err = parseDate(*body.StartDate); err != nil {
			return fail(c, err)
		}
	}
	if body.EndDate != nil {
		if strings.TrimSpace(*body.EndDate) == "" {
			in.ClearEndDate = true
		} else if in.EndDate, err = parseDate(*body.EndDate); err != nil {
			return fail(c, err)
		}
	}
	l, err := UpdateLink(db, actor, lid, in)
	if err != nil {
		return fail(c, err)
	}
	links, err := PersonLinks(db, actor, l.ContactID)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(links))
}

func (h *Handler) ChangeJob(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	pid, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		FromLinkID   *string `json:"from_link_id"`
		NewCompanyID string  `json:"new_company_id"`
		Title        string  `json:"title"`
		Department   string  `json:"department"`
		StartDate    string  `json:"start_date"`
	}
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	cid, err := parseID(req.NewCompanyID)
	if err != nil {
		return fail(c, invalid("new company is required"))
	}
	from, err := optID(req.FromLinkID)
	if err != nil {
		return fail(c, err)
	}
	start, err := parseDate(req.StartDate)
	if err != nil {
		return fail(c, err)
	}
	if _, err := ChangeJob(db, actor, ChangeJobInput{ContactID: pid, FromLinkID: from, NewCompanyID: cid, Title: req.Title, Department: req.Department, StartDate: start}); err != nil {
		return fail(c, err)
	}
	p, err := GetPerson(db, actor, pid)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Job change recorded", p))
}

// ---- timeline and provenance ----

func (h *Handler) timeline(c echo.Context, entity string) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	page, err := Timeline(db, actor, entity, id, intParam(c, "page"), intParam(c, "page_size"))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(page))
}

func (h *Handler) PersonTimeline(c echo.Context) error  { return h.timeline(c, EntityPerson) }
func (h *Handler) CompanyTimeline(c echo.Context) error { return h.timeline(c, EntityCompany) }

func (h *Handler) addInteraction(c echo.Context, entity string) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		Kind       string  `json:"kind"`
		Summary    string  `json:"summary"`
		OccurredAt string  `json:"occurred_at"`
		CompanyID  *string `json:"company_id"` // person notes may name the company they concern
	}
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	in := InteractionInput{Kind: req.Kind, Summary: req.Summary, SourceType: SourceManual}
	if req.OccurredAt != "" {
		t, err := time.Parse(time.RFC3339, req.OccurredAt)
		if err != nil {
			d, derr := parseDate(req.OccurredAt)
			if derr != nil || d == nil {
				return badRequest(c, "Invalid date")
			}
			t = *d
		}
		in.OccurredAt = t
	}
	if entity == EntityPerson {
		in.ContactID = &id
		if in.AccountID, err = optID(req.CompanyID); err != nil {
			return fail(c, err)
		}
	} else {
		in.AccountID = &id
	}
	if _, err := AddInteraction(db, actor, in); err != nil {
		return fail(c, err)
	}
	page, err := Timeline(db, actor, entity, id, 1, 20)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusCreated, response.Success(page))
}

func (h *Handler) AddPersonInteraction(c echo.Context) error {
	return h.addInteraction(c, EntityPerson)
}
func (h *Handler) AddCompanyInteraction(c echo.Context) error {
	return h.addInteraction(c, EntityCompany)
}

func (h *Handler) ConfirmField(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := ConfirmFieldValue(db, actor, id); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Value confirmed", nil))
}

// ---- companies ----

type companyRequest struct {
	Name               string         `json:"name"`
	LegalName          string         `json:"legal_name"`
	Domain             string         `json:"domain"`
	Website            string         `json:"website"`
	Industry           string         `json:"industry"`
	SizeBand           string         `json:"size_band"`
	RelationshipStage  string         `json:"relationship_stage"`
	Address            string         `json:"address"`
	District           string         `json:"district"`
	Province           string         `json:"province"`
	Country            string         `json:"country"`
	Phone              string         `json:"phone"`
	Email              string         `json:"email"`
	BackgroundNotes    string         `json:"background_notes"`
	ReputationNotes    string         `json:"reputation_notes"`
	Notes              string         `json:"notes"`
	RegistrationNumber string         `json:"registration_number"`
	TaxNumber          string         `json:"tax_number"`
	Aliases            []string       `json:"aliases"`
	Sites              []Site         `json:"sites"`
	ParentID           *string        `json:"parent_id"`
	ConfirmCreate      bool           `json:"confirm_create"`
	Source             *sourceRequest `json:"source"`
}

func (r companyRequest) toInput() (CompanyInput, error) {
	in := CompanyInput{
		Name: r.Name, LegalName: r.LegalName, Domain: r.Domain, Website: r.Website, Industry: r.Industry, SizeBand: r.SizeBand,
		LifecycleStage: r.RelationshipStage, Address: r.Address, District: r.District, Province: r.Province, Country: r.Country,
		Phone: r.Phone, Email: r.Email, BackgroundNotes: r.BackgroundNotes, ReputationNotes: r.ReputationNotes, Notes: r.Notes,
		RegistrationNumber: r.RegistrationNumber, TaxNumber: r.TaxNumber, Aliases: r.Aliases, Sites: r.Sites,
	}
	var err error
	in.ParentID, err = optID(r.ParentID)
	for _, v := range []string{r.Name, r.Phone, r.Email, r.Notes, r.BackgroundNotes, r.ReputationNotes, r.TaxNumber} {
		if ContainsMask(v) {
			return in, invalid("masked values cannot be saved")
		}
	}
	return in, err
}

func (h *Handler) ListCompanies(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	page, err := ListCompanies(db, actor, CompanyFilter{
		Search: c.QueryParam("search"), Industry: c.QueryParam("industry"), Stage: c.QueryParam("relationship_stage"),
		SizeBand: c.QueryParam("size_band"), Province: c.QueryParam("province"), Page: intParam(c, "page"), PageSize: intParam(c, "page_size"),
	})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(page))
}

func (h *Handler) CheckCompanyDuplicates(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req companyRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	if !AllowDupCheck(actor.UserID, time.Now()) {
		return c.JSON(http.StatusTooManyRequests, response.Error("Too many duplicate checks. Wait a minute and try again."))
	}
	res, err := MatchCompany(db, actor.TenantID, CompanyMatchInput{Name: req.Name, Website: req.Website, Domain: req.Domain, Email: req.Email, Phone: req.Phone, Aliases: req.Aliases, Masked: actor.Masked()})
	if err != nil {
		return fail(c, err)
	}
	auditDupCheck(db, actor, EntityCompany, supplied(map[string]string{"name": req.Name, "website": req.Website, "domain": req.Domain, "email": req.Email, "phone": req.Phone}), len(res.Candidates))
	return c.JSON(http.StatusOK, response.Success(res.MaskedForViewer(actor)))
}

func (h *Handler) CreateCompany(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req companyRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	in, err := req.toInput()
	if err != nil {
		return fail(c, err)
	}
	res, err := CreateCompany(db, actor, in, CreateOptions{ConfirmCreate: req.ConfirmCreate, Source: req.Source.toInput()})
	if err != nil {
		return fail(c, err)
	}
	if res.Outcome == OutcomeCreated {
		h.companyCreated(c, db, actor, res.ID)
	}
	return h.createResponse(c, actor, db, res, EntityCompany)
}

func (h *Handler) GetCompany(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	co, err := GetCompany(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(co))
}

func (h *Handler) UpdateCompany(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	body, err := decodeBody(c)
	if err != nil {
		return badRequest(c, "Invalid request body")
	}
	in := UpdateCompanyInput{Fields: map[string]string{}}
	for k, v := range body {
		switch k {
		case "aliases":
			arr, ok := v.([]interface{})
			if !ok {
				return badRequest(c, "aliases must be a list")
			}
			list := []string{}
			for _, it := range arr {
				if s, ok := it.(string); ok {
					list = append(list, s)
				}
			}
			in.Aliases = &list
		case "sites":
			arr, ok := v.([]interface{})
			if !ok {
				return badRequest(c, "sites must be a list")
			}
			sites := []Site{}
			for _, it := range arr {
				m, _ := it.(map[string]interface{})
				sites = append(sites, Site{Name: toString(m["name"]), Address: toString(m["address"]), District: toString(m["district"]), Province: toString(m["province"]), Country: toString(m["country"])})
			}
			in.Sites = &sites
		case "parent_id":
			s := ""
			if str, ok := v.(string); ok {
				s = str
			}
			in.ParentID = &s
		case "relationship_stage":
			s, _ := v.(string)
			in.Fields["lifecycle_stage"] = s
		case "confirm_duplicate":
			in.ConfirmDuplicate, _ = v.(bool)
		case "source", "people_count", "parent_name", "id":
		default:
			s, ok := v.(string)
			if !ok {
				return badRequest(c, "invalid value for "+k)
			}
			in.Fields[k] = s
		}
	}
	if _, err := UpdateCompany(db, actor, id, in); err != nil {
		return fail(c, err)
	}
	co, err := GetCompany(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Company updated", co))
}

func (h *Handler) CompanyPeople(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if _, err := loadAccount(db, actor.TenantID, id, false); err != nil {
		return fail(c, err)
	}
	links, err := CompanyLinks(db, actor, id, c.QueryParam("include_former") != "true")
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(links))
}

// CompanyDeals and CompanyContracts have no backing models yet. They return an
// honest empty list so the page can show an empty state instead of invented data.
func (h *Handler) CompanyDeals(c echo.Context) error     { return h.notAvailable(c, "Deals") }
func (h *Handler) CompanyContracts(c echo.Context) error { return h.notAvailable(c, "Contracts") }

func (h *Handler) notAvailable(c echo.Context, what string) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if _, err := loadAccount(db, actor.TenantID, id, false); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"items": []interface{}{}, "total": 0, "module_available": false, "message": what + " are not tracked yet.",
	}))
}

func (h *Handler) CompanyDocuments(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	if !services.UserHasPermission(clean(db), actor.User, "documents.read") {
		return c.JSON(http.StatusForbidden, response.Error("Forbidden: you do not have access to documents"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	docs, err := ListCompanyDocuments(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(docs))
}

func (h *Handler) LinkCompanyDocument(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	if !services.UserHasPermission(clean(db), actor.User, "documents.read") {
		return c.JSON(http.StatusForbidden, response.Error("Forbidden: you do not have access to documents"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		DocumentID string `json:"document_id"`
	}
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	did, err := parseID(req.DocumentID)
	if err != nil {
		return fail(c, invalid("document is required"))
	}
	if err := LinkDocument(db, actor, id, did); err != nil {
		return fail(c, err)
	}
	docs, err := ListCompanyDocuments(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusCreated, response.Success(docs))
}

func (h *Handler) UnlinkCompanyDocument(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	did, err := idParam(c, "doc_id")
	if err != nil {
		return fail(c, err)
	}
	if err := UnlinkDocument(db, actor, id, did); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Document unlinked", nil))
}

// ---- merge ----

func (h *Handler) Merge(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req struct {
		EntityType string `json:"entity_type"`
		SurvivorID string `json:"survivor_id"`
		MergedID   string `json:"merged_id"`
	}
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "Invalid request body")
	}
	sid, err := parseID(req.SurvivorID)
	if err != nil {
		return fail(c, err)
	}
	mid, err := parseID(req.MergedID)
	if err != nil {
		return fail(c, err)
	}
	var dto *MergeDTO
	switch strings.ToUpper(req.EntityType) {
	case EntityPerson:
		dto, err = MergePeople(db, actor, sid, mid)
	case EntityCompany:
		dto, err = MergeCompanies(db, actor, sid, mid)
	default:
		return badRequest(c, "entity_type must be PERSON or COMPANY")
	}
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Records merged", dto))
}

func (h *Handler) UndoMerge(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	dto, err := UndoMerge(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Merge undone", dto))
}

func (h *Handler) GetMerge(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	dto, err := GetMerge(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(dto))
}

func (h *Handler) ListMerges(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var eid *uuid.UUID
	if s := c.QueryParam("entity_id"); s != "" {
		id, err := parseID(s)
		if err != nil {
			return fail(c, err)
		}
		eid = &id
	}
	page, err := ListMerges(db, actor, strings.ToUpper(c.QueryParam("entity_type")), eid, intParam(c, "page"), intParam(c, "page_size"))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(page))
}

// ListDuplicates returns the possible duplicates queued for people who may see contact details.
func (h *Handler) ListDuplicates(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	if actor.Masked() {
		return c.JSON(http.StatusForbidden, response.Error("Not allowed"))
	}
	items, err := ListPossibleDuplicates(db, actor)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(items))
}

// ResolveDuplicate dismisses or merges a queued pair.
func (h *Handler) ResolveDuplicate(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	if actor.Masked() {
		return c.JSON(http.StatusForbidden, response.Error("Not allowed"))
	}
	id, err := idParam(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var body struct {
		Action     string `json:"action"`
		SurvivorID string `json:"survivor_id"`
	}
	if err := c.Bind(&body); err != nil {
		return badRequest(c, "Invalid request body")
	}
	var survivor *uuid.UUID
	if body.SurvivorID != "" {
		sid, err := parseID(body.SurvivorID)
		if err != nil {
			return fail(c, err)
		}
		survivor = &sid
	}
	if err := ResolvePossibleDuplicate(db, actor, id, body.Action, survivor); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]bool{"resolved": true}))
}
