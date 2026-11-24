package profiles

import (
	"sort"
	"strings"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Match levels.
const (
	MatchNone     = "NONE"
	MatchPossible = "POSSIBLE"
	MatchStrong   = "STRONG"
)

// Reason codes explaining a match.
const (
	ReasonEmail           = "EMAIL"
	ReasonPhone           = "PHONE"
	ReasonDomain          = "DOMAIN"
	ReasonName            = "NAME"
	ReasonAlias           = "ALIAS"
	ReasonSameCompany     = "SAME_COMPANY"
	ReasonPhoneOtherName  = "PHONE_DIFFERENT_NAME"
	ReasonContactDetails  = "CONTACT_DETAILS" // masked stand-in for EMAIL / PHONE / DOMAIN reasons
	possibleNameThreshold = 0.85
)

// Candidate is one existing record that may be the same as the incoming data.
type Candidate struct {
	ID          uuid.UUID `json:"id"`
	EntityType  string    `json:"entity_type"`
	Name        string    `json:"name"`
	CompanyName string    `json:"company_name,omitempty"`
	Level       string    `json:"level"`
	Score       float64   `json:"score"`
	Reasons     []string  `json:"reasons"`
	Label       string    `json:"label"`
}

// MatchResult is the outcome of a duplicate check.
type MatchResult struct {
	Level      string      `json:"level"`
	Candidates []Candidate `json:"candidates"`
}

// Best returns the top candidate, if any.
func (m *MatchResult) Best() *Candidate {
	if m == nil || len(m.Candidates) == 0 {
		return nil
	}
	return &m.Candidates[0]
}

// MaskedForViewer hides which contact detail matched, so a viewer who cannot
// see emails or phone numbers cannot use duplicate checks to probe them.
func (m *MatchResult) MaskedForViewer(actor Actor) *MatchResult {
	if m == nil || actor.CanSeeSensitive {
		return m
	}
	out := &MatchResult{Level: m.Level, Candidates: make([]Candidate, len(m.Candidates))}
	for i, c := range m.Candidates {
		c.Reasons = maskReasons(c.Reasons)
		out.Candidates[i] = c
	}
	return out
}

func maskReasons(in []string) []string {
	out := []string{}
	hidden := false
	for _, r := range in {
		switch r {
		case ReasonEmail, ReasonPhone, ReasonDomain, ReasonPhoneOtherName:
			hidden = true
		default:
			out = append(out, r)
		}
	}
	if hidden {
		out = append(out, ReasonContactDetails)
	}
	return out
}

func label(c Candidate) string {
	who := c.Name
	if c.CompanyName != "" {
		who += ", " + c.CompanyName
	}
	if c.Level == MatchStrong {
		return "Matches existing record " + who + "."
	}
	return "Possible duplicate of " + who + "."
}

// NamesCompatible reports whether two normalised person names could be the same
// person: equal, one a subset of the other, initials of each other, or very similar.
func NamesCompatible(a, b string) bool {
	if a == "" || b == "" {
		return true // nothing to contradict
	}
	if a == b || NameSimilarity(a, b) >= 0.75 {
		return true
	}
	ta, tb := strings.Fields(a), strings.Fields(b)
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	for _, x := range ta {
		found := false
		for _, y := range tb {
			if x == y || (len(x) == 1 && strings.HasPrefix(y, x)) || (len(y) == 1 && strings.HasPrefix(x, y)) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// PersonMatchInput is the data used to look for an existing person.
type PersonMatchInput struct {
	FirstName string
	LastName  string
	Email     string
	Phone     string
	CompanyID *uuid.UUID // improves name matches at the same company
	ExcludeID *uuid.UUID // the record being edited, if any
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// MatchPerson looks for existing people that may be the same as in.
// Strong: exact normalised email, or exact normalised phone with a compatible name.
// Possible: a shared phone with clearly different names, or a very similar name.
func MatchPerson(db *gorm.DB, tenantID string, in PersonMatchInput) (*MatchResult, error) {
	ne := NormalizeEmail(in.Email)
	np := NormalizePhone(in.Phone)
	nn := NormalizePersonName(in.FirstName, in.LastName)

	q := clean(db).Model(&models.Contact{}).Where("tenant_id = ? AND merged_into_id IS NULL", tenantID)
	if in.ExcludeID != nil {
		q = q.Where("id <> ?", *in.ExcludeID)
	}
	conds := []string{}
	args := []interface{}{}
	if ne != "" {
		conds = append(conds, "normalized_email = ?")
		args = append(args, ne)
	}
	if np != "" {
		conds = append(conds, "normalized_phone = ?")
		args = append(args, np)
	}
	for _, tok := range strings.Fields(nn) {
		if len(tok) >= 3 {
			conds = append(conds, `normalized_name LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(tok)+"%")
		}
	}
	if len(conds) == 0 {
		return &MatchResult{Level: MatchNone, Candidates: []Candidate{}}, nil
	}
	var rows []models.Contact
	if err := q.Where("("+strings.Join(conds, " OR ")+")", args...).Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}
	companies := companyNamesFor(db, tenantID, rows)
	sameCompany := map[uuid.UUID]bool{}
	if in.CompanyID != nil && len(rows) > 0 {
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		var linked []uuid.UUID
		clean(db).Model(&models.PersonCompanyLink{}).
			Where("tenant_id = ? AND account_id = ? AND contact_id IN ?", tenantID, *in.CompanyID, ids).
			Pluck("contact_id", &linked)
		for _, id := range linked {
			sameCompany[id] = true
		}
	}

	res := &MatchResult{Level: MatchNone, Candidates: []Candidate{}}
	for _, r := range rows {
		c := Candidate{ID: r.ID, EntityType: EntityPerson, Name: fullName(r.FirstName, r.LastName), CompanyName: companies[r.ID], Reasons: []string{}}
		sim := NameSimilarity(nn, r.NormalizedName)
		switch {
		case ne != "" && r.NormalizedEmail == ne:
			c.Level, c.Score = MatchStrong, 1.0
			c.Reasons = append(c.Reasons, ReasonEmail)
		case np != "" && r.NormalizedPhone == np && NamesCompatible(nn, r.NormalizedName):
			c.Level, c.Score = MatchStrong, 0.95
			c.Reasons = append(c.Reasons, ReasonPhone)
		case np != "" && r.NormalizedPhone == np:
			c.Level, c.Score = MatchPossible, 0.6
			c.Reasons = append(c.Reasons, ReasonPhoneOtherName)
		case sim >= possibleNameThreshold:
			c.Level, c.Score = MatchPossible, sim
			c.Reasons = append(c.Reasons, ReasonName)
		case sim >= 0.7 && sameCompany[r.ID]:
			c.Level, c.Score = MatchPossible, sim
			c.Reasons = append(c.Reasons, ReasonName)
		default:
			continue
		}
		if sameCompany[r.ID] {
			c.Reasons = append(c.Reasons, ReasonSameCompany)
			if c.Level == MatchPossible {
				c.Score += 0.05
			}
		}
		c.Label = label(c)
		res.Candidates = append(res.Candidates, c)
	}
	sortCandidates(res)
	return res, nil
}

func sortCandidates(res *MatchResult) {
	sort.SliceStable(res.Candidates, func(i, j int) bool {
		a, b := res.Candidates[i], res.Candidates[j]
		if a.Level != b.Level {
			return a.Level == MatchStrong
		}
		return a.Score > b.Score
	})
	if len(res.Candidates) > 10 {
		res.Candidates = res.Candidates[:10]
	}
	if len(res.Candidates) > 0 {
		res.Level = res.Candidates[0].Level
	}
}

// companyNamesFor maps each person to the name of their current company
// (an active primary link, else any active link, else the legacy account_id).
func companyNamesFor(db *gorm.DB, tenantID string, rows []models.Contact) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	if len(rows) == 0 {
		return out
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	type rec struct {
		ContactID uuid.UUID
		Name      string
	}
	var recs []rec
	clean(db).Table("person_company_links AS l").
		Select("l.contact_id AS contact_id, a.name AS name").
		Joins("JOIN accounts a ON a.id = l.account_id AND a.deleted_at IS NULL").
		Where("l.tenant_id = ? AND l.deleted_at IS NULL AND l.end_date IS NULL AND l.contact_id IN ?", tenantID, ids).
		Order("l.is_primary DESC, l.created_at DESC").
		Scan(&recs)
	for _, r := range recs {
		if _, ok := out[r.ContactID]; !ok {
			out[r.ContactID] = r.Name
		}
	}
	var legacy []uuid.UUID
	for _, r := range rows {
		if _, ok := out[r.ID]; !ok && r.AccountID != nil {
			legacy = append(legacy, r.ID)
		}
	}
	if len(legacy) > 0 {
		var recs2 []rec
		clean(db).Table("contacts c").
			Select("c.id AS contact_id, a.name AS name").
			Joins("JOIN accounts a ON a.id = c.account_id AND a.deleted_at IS NULL").
			Where("c.tenant_id = ? AND c.id IN ?", tenantID, legacy).Scan(&recs2)
		for _, r := range recs2 {
			out[r.ContactID] = r.Name
		}
	}
	return out
}

// CompanyMatchInput is the data used to look for an existing company.
type CompanyMatchInput struct {
	Name      string
	Website   string
	Domain    string
	Email     string // a non-free-mail address contributes its domain
	Phone     string
	Aliases   []string
	ExcludeID *uuid.UUID
}

func (in CompanyMatchInput) domains() []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range []string{in.Domain, in.Website, in.Email} {
		if d := CompanyDomain(s); d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// MatchCompany looks for existing companies that may be the same as in.
// Strong: the same company domain (free-mail domains ignored), or the same phone
// with a compatible name. Possible: equal normalised name, alias, or similar name.
func MatchCompany(db *gorm.DB, tenantID string, in CompanyMatchInput) (*MatchResult, error) {
	nn := NormalizeCompanyName(in.Name)
	np := NormalizePhone(in.Phone)
	domains := in.domains()
	names := map[string]bool{}
	if nn != "" {
		names[nn] = true
	}
	for _, al := range in.Aliases {
		if n := NormalizeCompanyName(al); n != "" {
			names[n] = true
		}
	}

	q := clean(db).Model(&models.Account{}).Where("tenant_id = ? AND merged_into_id IS NULL", tenantID)
	if in.ExcludeID != nil {
		q = q.Where("id <> ?", *in.ExcludeID)
	}
	conds := []string{}
	args := []interface{}{}
	if len(domains) > 0 {
		conds = append(conds, "domain IN ?")
		args = append(args, domains)
	}
	if np != "" {
		conds = append(conds, "normalized_phone = ?")
		args = append(args, np)
	}
	for n := range names {
		for _, tok := range strings.Fields(n) {
			if len(tok) >= 3 {
				conds = append(conds, `normalized_name LIKE ? ESCAPE '\'`, `lower(aliases) LIKE ? ESCAPE '\'`)
				p := "%" + escapeLike(tok) + "%"
				args = append(args, p, p)
			}
		}
	}
	if len(conds) == 0 {
		return &MatchResult{Level: MatchNone, Candidates: []Candidate{}}, nil
	}
	var rows []models.Account
	if err := q.Where("("+strings.Join(conds, " OR ")+")", args...).Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}

	res := &MatchResult{Level: MatchNone, Candidates: []Candidate{}}
	for _, r := range rows {
		c := Candidate{ID: r.ID, EntityType: EntityCompany, Name: r.Name, Reasons: []string{}}
		domainHit := false
		for _, d := range domains {
			if r.Domain != "" && r.Domain == d {
				domainHit = true
			}
		}
		bestName, aliasHit := 0.0, false
		for n := range names {
			if s := NameSimilarity(n, r.NormalizedName); s > bestName {
				bestName = s
			}
			for _, al := range jsonList(r.Aliases) {
				if NormalizeCompanyName(al) == n {
					aliasHit = true
				}
			}
		}
		switch {
		case domainHit:
			c.Level, c.Score = MatchStrong, 1.0
			c.Reasons = append(c.Reasons, ReasonDomain)
		case np != "" && r.NormalizedPhone == np && (nn == "" || bestName >= 0.6):
			c.Level, c.Score = MatchStrong, 0.95
			c.Reasons = append(c.Reasons, ReasonPhone)
		case aliasHit:
			c.Level, c.Score = MatchPossible, 0.95
			c.Reasons = append(c.Reasons, ReasonAlias)
		case bestName >= possibleNameThreshold:
			c.Level, c.Score = MatchPossible, bestName
			c.Reasons = append(c.Reasons, ReasonName)
		case np != "" && r.NormalizedPhone == np:
			c.Level, c.Score = MatchPossible, 0.6
			c.Reasons = append(c.Reasons, ReasonPhoneOtherName)
		default:
			continue
		}
		c.Label = label(c)
		res.Candidates = append(res.Candidates, c)
	}
	sortCandidates(res)
	return res, nil
}
