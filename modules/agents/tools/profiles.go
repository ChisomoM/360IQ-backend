package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"backend/modules/agents"
	"backend/modules/profiles"

	"github.com/google/uuid"
)

// Read tool names over profiles.
const (
	NameMatchCompany = "profiles_match_company"
	NameMatchPerson  = "profiles_match_person"
	NameGetCompany   = "profiles_get_company"
	NameListPeople   = "profiles_list_people"
)

// Output bounds for profile reads.
const (
	peoplePageSize = 25
	maxPeoplePages = 40
	maxNotesRunes  = 1500
	maxFieldRunes  = 300
)

// candidateOut is a match candidate as the model sees it. Masking for users
// without profiles.view_sensitive is applied before this (MaskedForViewer).
type candidateOut struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	CompanyName string   `json:"company_name,omitempty"`
	Level       string   `json:"level"`
	Reasons     []string `json:"reasons"`
}

type matchOut struct {
	Level      string         `json:"level"`
	Candidates []candidateOut `json:"candidates"`
	Note       string         `json:"note"`
}

func matchResult(name string, res *profiles.MatchResult, what string) (agents.ToolResult, error) {
	out := matchOut{Level: res.Level, Candidates: []candidateOut{}}
	for _, c := range res.Candidates {
		out.Candidates = append(out.Candidates, candidateOut{
			ID: c.ID.String(), Name: clipText(c.Name, maxFieldRunes), CompanyName: clipText(c.CompanyName, maxFieldRunes),
			Level: c.Level, Reasons: c.Reasons,
		})
	}
	switch {
	case len(out.Candidates) == 0:
		out.Note = "No existing " + what + " matches. That is not proof that none exists."
	case res.Level == profiles.MatchStrong:
		out.Note = "STRONG means an exact identifier matched. Check the candidate before treating it as the same " + what + "."
	default:
		out.Note = "POSSIBLE candidates are similar names only. Do not treat them as the same " + what + " without other evidence."
	}
	return jsonResult(name, out, fmt.Sprintf("%d candidates, %s", len(out.Candidates), res.Level))
}

// matchCompanyTool looks for existing companies in the tenant.
type matchCompanyTool struct{ baseTool }

func newMatchCompany() agents.Tool {
	return matchCompanyTool{baseTool{
		name: NameMatchCompany,
		description: "Look for companies already in this organisation's records that may be the company you are researching. " +
			"Give the name and, when known, the website or domain (empty string when not known). " +
			"Returns up to 10 candidates with a match level (STRONG or POSSIBLE) and the reasons. Use it before proposing a new company or a link.",
		schema: object(map[string]any{
			"name":    str("Company name as found."),
			"website": str("Website URL, or empty string."),
			"domain":  str("Company email or web domain such as example.co.zm, or empty string."),
		}),
		class:      agents.ToolRead,
		permission: PermProfiles,
	}}
}

func (t matchCompanyTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := actorError(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in struct {
		Name    string `json:"name"`
		Website string `json:"website"`
		Domain  string `json:"domain"`
	}
	if err := decode(input, &in); err != nil {
		return inputError(t.name, err), nil
	}
	if strings.TrimSpace(in.Name) == "" && strings.TrimSpace(in.Website) == "" && strings.TrimSpace(in.Domain) == "" {
		return userError(t.name, "Give at least a name, a website or a domain.", "nothing to match"), nil
	}
	a := tc.Actor
	res, err := profiles.MatchCompany(tc.DB.WithContext(ctx), a.TenantID, profiles.CompanyMatchInput{
		Masked: a.Masked(), Name: clipText(in.Name, maxFieldRunes), Website: clipText(in.Website, maxFieldRunes), Domain: clipText(in.Domain, maxFieldRunes),
	})
	if err != nil {
		return agents.ToolResult{}, err
	}
	return matchResult(t.name, res.MaskedForViewer(a), "company")
}

// matchPersonTool looks for existing people in the tenant by name. It takes
// no email or phone: agents do not need contact details to match, and a
// guessed detail must never be confirmable through a match.
type matchPersonTool struct{ baseTool }

func newMatchPerson() agents.Tool {
	return matchPersonTool{baseTool{
		name: NameMatchPerson,
		description: "Look for people already in this organisation's records who may be the person you found. " +
			"Give the first and last name, and the id of their company in these records when known (empty string when not). " +
			"Returns up to 10 candidates with a match level and the reasons. Name matches are never certain.",
		schema: object(map[string]any{
			"first_name": str("First name as found."),
			"last_name":  str("Last name as found."),
			"company_id": str("Id of the person's company in these records (from profiles_match_company), or empty string."),
		}),
		class:        agents.ToolRead,
		permission:   PermProfiles,
		personalData: true,
	}}
}

func (t matchPersonTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := actorError(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		CompanyID string `json:"company_id"`
	}
	if err := decode(input, &in); err != nil {
		return inputError(t.name, err), nil
	}
	if strings.TrimSpace(in.FirstName) == "" && strings.TrimSpace(in.LastName) == "" {
		return userError(t.name, "Give a first or last name.", "nothing to match"), nil
	}
	companyID, err := optionalID(in.CompanyID)
	if err != nil {
		return userError(t.name, "company_id is not a valid id. Use an id from profiles_match_company, or an empty string.", "bad company id"), nil
	}
	a := tc.Actor
	res, err := profiles.MatchPerson(tc.DB.WithContext(ctx), a.TenantID, profiles.PersonMatchInput{
		Masked: true, FirstName: clipText(in.FirstName, maxFieldRunes), LastName: clipText(in.LastName, maxFieldRunes), CompanyID: companyID,
	})
	if err != nil {
		return agents.ToolResult{}, err
	}
	return matchResult(t.name, res.MaskedForViewer(a), "person")
}

// companyOut is the part of a company record an agent needs for research.
// Phone, email, tax number and internal notes are left out: research does
// not need them, and leaving them out keeps personal data out of the model's
// context. Background and reputation notes are masked for users without
// profiles.view_sensitive.
type companyOut struct {
	Notice             string   `json:"notice"`
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	LegalName          string   `json:"legal_name"`
	Aliases            []string `json:"aliases"`
	Domain             string   `json:"domain"`
	Website            string   `json:"website"`
	Industry           string   `json:"industry"`
	SizeBand           string   `json:"size_band"`
	RelationshipStage  string   `json:"relationship_stage"`
	Address            string   `json:"address"`
	District           string   `json:"district"`
	Province           string   `json:"province"`
	Country            string   `json:"country"`
	ParentID           *string  `json:"parent_id"`
	ParentName         string   `json:"parent_name"`
	RegistrationNumber string   `json:"registration_number"`
	BackgroundNotes    string   `json:"background_notes"`
	ReputationNotes    string   `json:"reputation_notes"`
	Status             string   `json:"status"`
	PeopleCount        int64    `json:"people_count"`
	Masked             bool     `json:"sensitive_masked"`
}

type getCompanyTool struct{ baseTool }

func newGetCompany() agents.Tool {
	return getCompanyTool{baseTool{
		name: NameGetCompany,
		description: "Read one company from this organisation's records by id: names, aliases, domain, website, industry, size, location, " +
			"parent, registration number, background and reputation notes, and how many people are linked. Use it to know what is already recorded before proposing changes.",
		schema: object(map[string]any{
			"company_id": str("Company id from the run input or from profiles_match_company."),
		}),
		class:        agents.ToolRead,
		permission:   PermProfiles,
		personalData: true,
	}}
}

func (t getCompanyTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := actorError(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in struct {
		CompanyID string `json:"company_id"`
	}
	if err := decode(input, &in); err != nil {
		return inputError(t.name, err), nil
	}
	id, err := uuid.Parse(strings.TrimSpace(in.CompanyID))
	if err != nil {
		return userError(t.name, "company_id is not a valid id.", "bad company id"), nil
	}
	c, err := profiles.GetCompany(tc.DB.WithContext(ctx), tc.Actor, id)
	if errors.Is(err, profiles.ErrNotFound) {
		return userError(t.name, "No company with that id in these records.", "not found"), nil
	}
	if err != nil {
		return agents.ToolResult{}, err
	}
	aliases := make([]string, 0, len(c.Aliases))
	for i, al := range c.Aliases {
		if i >= 20 {
			break
		}
		aliases = append(aliases, clipText(al, maxFieldRunes))
	}
	out := companyOut{
		Notice: DataNotice, ID: c.ID, Name: c.Name, LegalName: c.LegalName, Aliases: aliases, Domain: c.Domain,
		Website: clipText(c.Website, maxFieldRunes), Industry: c.Industry, SizeBand: c.SizeBand, RelationshipStage: c.RelationshipStage,
		Address: clipText(c.Address, maxFieldRunes), District: c.District, Province: c.Province, Country: c.Country,
		ParentID: c.ParentID, ParentName: c.ParentName, RegistrationNumber: c.RegistrationNumber,
		BackgroundNotes: clipText(c.BackgroundNotes, maxNotesRunes), ReputationNotes: clipText(c.ReputationNotes, maxNotesRunes),
		Status: c.Status, PeopleCount: c.PeopleCount, Masked: c.Masked,
	}
	return jsonResult(t.name, out, "company "+c.ID)
}

// personOut is a person in a list. Contact details, notes, interests, needs
// and commitments are left out (see companyOut).
type personOut struct {
	ID          string  `json:"id"`
	FullName    string  `json:"full_name"`
	Title       string  `json:"title"`
	Department  string  `json:"department"`
	Seniority   string  `json:"seniority"`
	BuyingRole  string  `json:"buying_role"`
	CompanyID   *string `json:"company_id"`
	CompanyName string  `json:"company_name"`
	Status      string  `json:"status"`
}

type peopleOut struct {
	Notice   string      `json:"notice"`
	People   []personOut `json:"people"`
	Total    int64       `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
	HasMore  bool        `json:"has_more"`
}

type listPeopleTool struct{ baseTool }

func newListPeople() agents.Tool {
	return listPeopleTool{baseTool{
		name: NameListPeople,
		description: "List people in this organisation's records, optionally only those currently linked to one company, or matching a search " +
			"on name, title or company name. Returns name, title, department, seniority, buying role and current company, 25 per page. Contact details are not returned.",
		schema: object(map[string]any{
			"company_id": str("Only people currently linked to this company id, or empty string for any company."),
			"search":     str("Words to match in names, titles or company names, or empty string."),
			"page":       integer("Page number starting at 1."),
		}),
		class:        agents.ToolRead,
		permission:   PermProfiles,
		personalData: true,
	}}
}

func (t listPeopleTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := actorError(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in struct {
		CompanyID string `json:"company_id"`
		Search    string `json:"search"`
		Page      int    `json:"page"`
	}
	if err := decode(input, &in); err != nil {
		return inputError(t.name, err), nil
	}
	companyID, err := optionalID(in.CompanyID)
	if err != nil {
		return userError(t.name, "company_id is not a valid id, or use an empty string.", "bad company id"), nil
	}
	f := profiles.PersonFilter{Search: clipText(in.Search, maxFieldRunes), Page: clamp(in.Page, 1, 1, maxPeoplePages), PageSize: peoplePageSize}
	if companyID != nil {
		f.CompanyID = companyID.String()
	}
	// Search on hidden values (email, phone, notes) is turned off for every
	// agent call, whatever the user may see: agents search by name.
	actor := tc.Actor
	actor.CanSeeSensitive = false
	page, err := profiles.ListPeople(tc.DB.WithContext(ctx), actor, f)
	if err != nil {
		return agents.ToolResult{}, err
	}
	items, _ := page.Items.([]profiles.PersonDTO)
	out := peopleOut{Notice: DataNotice, People: []personOut{}, Total: page.Total, Page: page.Page, PageSize: page.PageSize}
	for _, p := range items {
		out.People = append(out.People, personOut{
			ID: p.ID, FullName: clipText(p.FullName, maxFieldRunes), Title: clipText(p.Title, maxFieldRunes),
			Department: clipText(p.Department, maxFieldRunes), Seniority: p.Seniority, BuyingRole: p.BuyingRole,
			CompanyID: p.CompanyID, CompanyName: clipText(p.CompanyName, maxFieldRunes), Status: p.Status,
		})
	}
	out.HasMore = int64(page.Page*page.PageSize) < page.Total && page.Page < maxPeoplePages
	return jsonResult(t.name, out, fmt.Sprintf("%d of %d people", len(out.People), page.Total))
}

// optionalID parses an id that may be an empty string.
func optionalID(s string) (*uuid.UUID, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}
