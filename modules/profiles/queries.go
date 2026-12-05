package profiles

import (
	"fmt"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// userAuthored interaction kinds hold free text that may be sensitive.
var userAuthoredKinds = map[string]bool{
	"NOTE": true, "CALL": true, "MEETING": true, "EMAIL": true, "LEAD_FORM": true, "CARD_SCAN": true, "VOICE_NOTE": true,
}

// LinkDTO is one person-company link.
type LinkDTO struct {
	ID          string  `json:"id"`
	PersonID    string  `json:"person_id"`
	PersonName  string  `json:"person_name,omitempty"`
	CompanyID   string  `json:"company_id"`
	CompanyName string  `json:"company_name"`
	Title       string  `json:"title"`
	Department  string  `json:"department"`
	StartDate   *string `json:"start_date"`
	EndDate     *string `json:"end_date"`
	IsPrimary   bool    `json:"is_primary"`
	Active      bool    `json:"active"`
}

// PersonDTO is a person as returned by the API. Sensitive fields are masked
// for viewers without profiles.view_sensitive.
type PersonDTO struct {
	ID               string           `json:"id"`
	FirstName        string           `json:"first_name"`
	LastName         string           `json:"last_name"`
	FullName         string           `json:"full_name"`
	Title            string           `json:"title"`
	Department       string           `json:"department"`
	Seniority        string           `json:"seniority"`
	BuyingRole       string           `json:"buying_role"`
	Email            string           `json:"email"`
	Phone            string           `json:"phone"`
	LinkedInURL      string           `json:"linkedin_url"`
	PreferredChannel string           `json:"preferred_channel"`
	ConsentStatus    string           `json:"consent_status"`
	Interests        []string         `json:"interests"`
	StatedNeeds      string           `json:"stated_needs"`
	Commitments      string           `json:"commitments"`
	Notes            string           `json:"notes"`
	Status           string           `json:"status"`
	CompanyID        *string          `json:"company_id"`
	CompanyName      string           `json:"company_name"`
	Links            []LinkDTO        `json:"links,omitempty"`
	Provenance       []FieldSourceDTO `json:"provenance,omitempty"`
	Masked           bool             `json:"sensitive_masked"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
}

// CompanyDTO is a company as returned by the API.
type CompanyDTO struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	LegalName          string           `json:"legal_name"`
	Aliases            []string         `json:"aliases"`
	Domain             string           `json:"domain"`
	Website            string           `json:"website"`
	Industry           string           `json:"industry"`
	SizeBand           string           `json:"size_band"`
	RelationshipStage  string           `json:"relationship_stage"`
	Address            string           `json:"address"`
	District           string           `json:"district"`
	Province           string           `json:"province"`
	Country            string           `json:"country"`
	Sites              []Site           `json:"sites"`
	ParentID           *string          `json:"parent_id"`
	ParentName         string           `json:"parent_name"`
	Phone              string           `json:"phone"`
	Email              string           `json:"email"`
	BackgroundNotes    string           `json:"background_notes"`
	ReputationNotes    string           `json:"reputation_notes"`
	Notes              string           `json:"notes"`
	RegistrationNumber string           `json:"registration_number"`
	TaxNumber          string           `json:"tax_number"`
	Status             string           `json:"status"`
	PeopleCount        int64            `json:"people_count"`
	Provenance         []FieldSourceDTO `json:"provenance,omitempty"`
	Masked             bool             `json:"sensitive_masked"`
	CreatedAt          time.Time        `json:"created_at"`
	UpdatedAt          time.Time        `json:"updated_at"`
}

// FieldSourceDTO is one stored value of a field and where it came from.
type FieldSourceDTO struct {
	ID         string    `json:"id"`
	Field      string    `json:"field"`
	Value      string    `json:"value"`
	SourceType string    `json:"source_type"`
	SourceRef  string    `json:"source_ref"`
	Status     string    `json:"status"`
	Confidence float64   `json:"confidence"`
	AddedBy    string    `json:"added_by"`
	AddedAt    time.Time `json:"added_at"`
	IsCurrent  bool      `json:"is_current"`
}

// InteractionDTO is one timeline entry.
type InteractionDTO struct {
	ID          string    `json:"id"`
	PersonID    *string   `json:"person_id"`
	PersonName  string    `json:"person_name,omitempty"`
	CompanyID   *string   `json:"company_id"`
	CompanyName string    `json:"company_name,omitempty"`
	Kind        string    `json:"kind"`
	Summary     string    `json:"summary"`
	SourceType  string    `json:"source_type"`
	OccurredAt  time.Time `json:"occurred_at"`
	CreatedBy   string    `json:"created_by"`
}

// Page is a paged list.
type Page struct {
	Items    interface{} `json:"items"`
	Total    int64       `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format("2006-01-02")
	return &s
}

func idStr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func pageArgs(page, size int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size, (page - 1) * size
}

func likeTerm(s string) string { return "%" + escapeLike(strings.ToLower(strings.TrimSpace(s))) + "%" }

// ---- people ----

func personDTO(c *models.Contact, companyName string, actor Actor) PersonDTO {
	m := actor.Masked()
	interests := jsonList(c.Interests)
	if m && len(interests) > 0 {
		interests = []string{MaskText("x")}
	}
	return PersonDTO{
		ID: c.ID.String(), FirstName: c.FirstName, LastName: c.LastName, FullName: fullName(c.FirstName, c.LastName),
		Title: c.JobTitle, Department: c.Department, Seniority: c.Seniority, BuyingRole: c.BuyingRole,
		Email: MaskIf(m, "email", c.Email), Phone: MaskIf(m, "phone", firstNonEmpty(c.Phone, c.Mobile)),
		LinkedInURL: MaskIf(m, "linkedin_url", c.LinkedInURL), PreferredChannel: c.PreferredChannel,
		ConsentStatus: c.ConsentStatus, Interests: interests,
		StatedNeeds: MaskIf(m, "stated_needs", c.StatedNeeds), Commitments: MaskIf(m, "commitments", c.Commitments),
		Notes: MaskIf(m, "notes", c.Notes), Status: c.Status, CompanyID: idStr(c.AccountID), CompanyName: companyName,
		Masked: m, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

// PersonFilter filters the people list.
type PersonFilter struct {
	Search     string
	CompanyID  string
	BuyingRole string
	Seniority  string
	Consent    string
	Page       int
	PageSize   int
}

// ListPeople returns a page of people. Search matches names, titles and company
// names for everyone; email, phone and notes are searched only for viewers who
// may see them, so masked viewers cannot probe hidden values.
func ListPeople(db *gorm.DB, actor Actor, f PersonFilter) (*Page, error) {
	page, size, offset := pageArgs(f.Page, f.PageSize)
	q := clean(db).Model(&models.Contact{}).Where("contacts.tenant_id = ? AND contacts.merged_into_id IS NULL", actor.TenantID)
	if s := strings.TrimSpace(f.Search); s != "" {
		term := likeTerm(s)
		conds := []string{
			`lower(contacts.first_name) LIKE @t ESCAPE '\'`, `lower(contacts.last_name) LIKE @t ESCAPE '\'`,
			`lower(contacts.job_title) LIKE @t ESCAPE '\'`, `contacts.normalized_name LIKE @t ESCAPE '\'`,
			`EXISTS (SELECT 1 FROM person_company_links l JOIN accounts a ON a.id = l.account_id AND a.deleted_at IS NULL
				WHERE l.contact_id = contacts.id AND l.deleted_at IS NULL AND l.end_date IS NULL
				AND (lower(a.name) LIKE @t ESCAPE '\' OR a.normalized_name LIKE @t ESCAPE '\'))`,
		}
		args := map[string]interface{}{"t": term}
		if actor.CanSeeSensitive {
			conds = append(conds, `lower(contacts.email) LIKE @t ESCAPE '\'`, `lower(contacts.notes) LIKE @t ESCAPE '\'`)
			if d := NormalizePhone(s); d != "" {
				conds = append(conds, `contacts.normalized_phone LIKE @p ESCAPE '\'`)
				args["p"] = "%" + escapeLike(strings.TrimPrefix(d, "+")) + "%"
			} else if digits := onlyDigits(s); len(digits) >= 4 {
				conds = append(conds, `contacts.normalized_phone LIKE @p ESCAPE '\'`)
				args["p"] = "%" + digits + "%"
			}
		}
		q = q.Where("("+strings.Join(conds, " OR ")+")", args)
	}
	if f.CompanyID != "" {
		id, err := parseID(f.CompanyID)
		if err != nil {
			return nil, err
		}
		q = q.Where("EXISTS (SELECT 1 FROM person_company_links l WHERE l.contact_id = contacts.id AND l.account_id = ? AND l.deleted_at IS NULL AND l.end_date IS NULL)", id)
	}
	if f.BuyingRole != "" {
		q = q.Where("contacts.buying_role = ?", f.BuyingRole)
	}
	if f.Seniority != "" {
		q = q.Where("contacts.seniority = ?", f.Seniority)
	}
	if f.Consent != "" {
		q = q.Where("contacts.consent_status = ?", f.Consent)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.Contact
	if err := q.Order("contacts.updated_at DESC, contacts.id").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	names := companyNamesFor(db, actor.TenantID, rows)
	items := make([]PersonDTO, len(rows))
	for i := range rows {
		items[i] = personDTO(&rows[i], names[rows[i].ID], actor)
	}
	return &Page{Items: items, Total: total, Page: page, PageSize: size}, nil
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// GetPerson returns the person with links and per-field provenance.
func GetPerson(db *gorm.DB, actor Actor, id uuid.UUID) (*PersonDTO, error) {
	c, err := loadContact(db, actor.TenantID, id, false)
	if err != nil {
		return nil, err
	}
	names := companyNamesFor(db, actor.TenantID, []models.Contact{*c})
	dto := personDTO(c, names[c.ID], actor)
	if dto.Links, err = PersonLinks(db, actor, id); err != nil {
		return nil, err
	}
	if dto.Provenance, err = FieldSources(db, actor, EntityPerson, id); err != nil {
		return nil, err
	}
	return &dto, nil
}

// PersonLinks lists every link of a person, current first then newest.
func PersonLinks(db *gorm.DB, actor Actor, personID uuid.UUID) ([]LinkDTO, error) {
	return queryLinks(db, actor, "l.contact_id = ?", personID, "")
}

// CompanyLinks lists links to a company; activeOnly limits to current people.
func CompanyLinks(db *gorm.DB, actor Actor, companyID uuid.UUID, activeOnly bool) ([]LinkDTO, error) {
	extra := ""
	if activeOnly {
		extra = " AND l.end_date IS NULL"
	}
	return queryLinks(db, actor, "l.account_id = ?"+extra, companyID, "")
}

func queryLinks(db *gorm.DB, actor Actor, where string, arg uuid.UUID, _ string) ([]LinkDTO, error) {
	type rec struct {
		models.PersonCompanyLink
		CompanyName string
		FirstName   string
		LastName    string
	}
	var recs []rec
	err := clean(db).Table("person_company_links AS l").
		Select("l.*, a.name AS company_name, c.first_name AS first_name, c.last_name AS last_name").
		Joins("JOIN accounts a ON a.id = l.account_id AND a.deleted_at IS NULL").
		Joins("JOIN contacts c ON c.id = l.contact_id AND c.deleted_at IS NULL AND c.merged_into_id IS NULL").
		Where("l.tenant_id = ? AND l.deleted_at IS NULL AND "+where, actor.TenantID, arg).
		Order("(l.end_date IS NULL) DESC, l.is_primary DESC, l.start_date DESC NULLS LAST, l.created_at DESC").
		Scan(&recs).Error
	if err != nil {
		return nil, err
	}
	out := make([]LinkDTO, len(recs))
	for i, r := range recs {
		out[i] = LinkDTO{
			ID: r.ID.String(), PersonID: r.ContactID.String(), PersonName: fullName(r.FirstName, r.LastName),
			CompanyID: r.AccountID.String(), CompanyName: r.CompanyName, Title: r.Title, Department: r.Department,
			StartDate: dateStr(r.StartDate), EndDate: dateStr(r.EndDate), IsPrimary: r.IsPrimary, Active: r.EndDate == nil,
		}
	}
	return out, nil
}

// ---- companies ----

func companyDTO(a *models.Account, parentName string, people int64, actor Actor) CompanyDTO {
	m := actor.Masked()
	return CompanyDTO{
		ID: a.ID.String(), Name: a.Name, LegalName: a.LegalName, Aliases: jsonList(a.Aliases), Domain: a.Domain,
		Website: a.Website, Industry: a.Industry, SizeBand: a.SizeBand, RelationshipStage: a.LifecycleStage,
		Address: a.Address, District: a.District, Province: a.Province, Country: a.Country, Sites: parseSites(a.Sites),
		ParentID: idStr(a.ParentAccountID), ParentName: parentName,
		Phone: MaskIf(m, "phone", a.Phone), Email: MaskIf(m, "email", a.Email),
		BackgroundNotes: MaskIf(m, "background_notes", a.BackgroundNotes), ReputationNotes: MaskIf(m, "reputation_notes", a.ReputationNotes),
		Notes: MaskIf(m, "notes", a.Notes), RegistrationNumber: a.RegistrationNumber, TaxNumber: MaskIf(m, "tax_number", a.TaxNumber),
		Status: a.Status, PeopleCount: people, Masked: m, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

// CompanyFilter filters the companies list.
type CompanyFilter struct {
	Search   string
	Industry string
	Stage    string
	SizeBand string
	Province string
	Page     int
	PageSize int
}

// ListCompanies returns a page of companies. Phone and email are searched only
// for viewers allowed to see them.
func ListCompanies(db *gorm.DB, actor Actor, f CompanyFilter) (*Page, error) {
	page, size, offset := pageArgs(f.Page, f.PageSize)
	q := clean(db).Model(&models.Account{}).Where("accounts.tenant_id = ? AND accounts.merged_into_id IS NULL", actor.TenantID)
	if s := strings.TrimSpace(f.Search); s != "" {
		term := likeTerm(s)
		conds := []string{
			`lower(accounts.name) LIKE @t ESCAPE '\'`, `accounts.normalized_name LIKE @t ESCAPE '\'`,
			`lower(accounts.aliases) LIKE @t ESCAPE '\'`, `lower(accounts.domain) LIKE @t ESCAPE '\'`,
			`lower(accounts.industry) LIKE @t ESCAPE '\'`,
		}
		args := map[string]interface{}{"t": term}
		if actor.CanSeeSensitive {
			conds = append(conds, `lower(accounts.email) LIKE @t ESCAPE '\'`)
			if digits := onlyDigits(s); len(digits) >= 4 {
				conds = append(conds, `accounts.normalized_phone LIKE @p ESCAPE '\'`)
				args["p"] = "%" + digits + "%"
			}
		}
		q = q.Where("("+strings.Join(conds, " OR ")+")", args)
	}
	if f.Industry != "" {
		q = q.Where("LOWER(accounts.industry) = LOWER(?)", strings.TrimSpace(f.Industry))
	}
	if f.Stage != "" {
		q = q.Where("accounts.lifecycle_stage = ?", f.Stage)
	}
	if f.SizeBand != "" {
		q = q.Where("accounts.size_band = ?", f.SizeBand)
	}
	if f.Province != "" {
		q = q.Where("LOWER(accounts.province) = LOWER(?)", strings.TrimSpace(f.Province))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.Account
	if err := q.Order("lower(accounts.name), accounts.id").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	counts := peopleCounts(db, actor.TenantID, rows)
	items := make([]CompanyDTO, len(rows))
	for i := range rows {
		items[i] = companyDTO(&rows[i], "", counts[rows[i].ID], actor)
	}
	return &Page{Items: items, Total: total, Page: page, PageSize: size}, nil
}

func peopleCounts(db *gorm.DB, tenantID string, rows []models.Account) map[uuid.UUID]int64 {
	out := map[uuid.UUID]int64{}
	if len(rows) == 0 {
		return out
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	type rec struct {
		AccountID uuid.UUID
		N         int64
	}
	var recs []rec
	clean(db).Table("person_company_links AS l").
		Select("l.account_id AS account_id, COUNT(DISTINCT l.contact_id) AS n").
		Joins("JOIN contacts c ON c.id = l.contact_id AND c.deleted_at IS NULL AND c.merged_into_id IS NULL").
		Where("l.tenant_id = ? AND l.deleted_at IS NULL AND l.end_date IS NULL AND l.account_id IN ?", tenantID, ids).
		Group("l.account_id").Scan(&recs)
	for _, r := range recs {
		out[r.AccountID] = r.N
	}
	return out
}

// GetCompany returns the company with per-field provenance.
func GetCompany(db *gorm.DB, actor Actor, id uuid.UUID) (*CompanyDTO, error) {
	a, err := loadAccount(db, actor.TenantID, id, false)
	if err != nil {
		return nil, err
	}
	parentName := ""
	if a.ParentAccountID != nil {
		var p models.Account
		if clean(db).Select("name").Where("tenant_id = ? AND id = ?", actor.TenantID, *a.ParentAccountID).First(&p).Error == nil {
			parentName = p.Name
		}
	}
	dto := companyDTO(a, parentName, peopleCounts(db, actor.TenantID, []models.Account{*a})[a.ID], actor)
	if dto.Provenance, err = FieldSources(db, actor, EntityCompany, id); err != nil {
		return nil, err
	}
	return &dto, nil
}

// ---- provenance ----

// FieldSources returns every stored value of every field of an entity, newest first.
// Values of sensitive fields are masked for masked viewers.
func FieldSources(db *gorm.DB, actor Actor, entityType string, entityID uuid.UUID) ([]FieldSourceDTO, error) {
	var rows []models.ProfileFieldValue
	if err := clean(db).Where("tenant_id = ? AND entity_type = ? AND entity_id = ?", actor.TenantID, entityType, entityID).
		Order("created_at DESC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	userNames := userNameMap(db, actor.TenantID, func(add func(*uuid.UUID)) {
		for i := range rows {
			add(rows[i].AddedBy)
		}
	})
	out := make([]FieldSourceDTO, len(rows))
	for i, r := range rows {
		v := r.Value
		if actor.Masked() {
			v = MaskValue(r.Field, v)
		}
		out[i] = FieldSourceDTO{
			ID: r.ID.String(), Field: r.Field, Value: v, SourceType: r.SourceType, SourceRef: r.SourceRef, Status: r.Status,
			Confidence: r.Confidence, AddedAt: r.CreatedAt, IsCurrent: r.IsCurrent,
		}
		if r.AddedBy != nil {
			out[i].AddedBy = userNames[*r.AddedBy]
		}
	}
	return out, nil
}

func userNameMap(db *gorm.DB, tenantID string, collect func(add func(*uuid.UUID))) map[uuid.UUID]string {
	set := map[uuid.UUID]bool{}
	collect(func(id *uuid.UUID) {
		if id != nil {
			set[*id] = true
		}
	})
	out := map[uuid.UUID]string{}
	if len(set) == 0 {
		return out
	}
	ids := make([]uuid.UUID, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	var users []models.User
	clean(db).Select("id", "first_name", "last_name", "email").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&users)
	for _, u := range users {
		n := fullName(u.FirstName, u.LastName)
		if n == "" {
			n = "User"
		}
		out[u.ID] = n
	}
	return out
}

// ---- timeline ----

func timelineDTOs(db *gorm.DB, actor Actor, rows []models.ProfileInteraction) []InteractionDTO {
	userNames := userNameMap(db, actor.TenantID, func(add func(*uuid.UUID)) {
		for i := range rows {
			add(rows[i].CreatedBy)
		}
	})
	personIDs, companyIDs := []uuid.UUID{}, []uuid.UUID{}
	for _, r := range rows {
		if r.ContactID != nil {
			personIDs = append(personIDs, *r.ContactID)
		}
		if r.AccountID != nil {
			companyIDs = append(companyIDs, *r.AccountID)
		}
	}
	pn, cn := map[uuid.UUID]string{}, map[uuid.UUID]string{}
	if len(personIDs) > 0 {
		var cs []models.Contact
		clean(db).Unscoped().Select("id", "first_name", "last_name").Where("tenant_id = ? AND id IN ?", actor.TenantID, personIDs).Find(&cs)
		for _, c := range cs {
			pn[c.ID] = fullName(c.FirstName, c.LastName)
		}
	}
	if len(companyIDs) > 0 {
		var as []models.Account
		clean(db).Unscoped().Select("id", "name").Where("tenant_id = ? AND id IN ?", actor.TenantID, companyIDs).Find(&as)
		for _, a := range as {
			cn[a.ID] = a.Name
		}
	}
	out := make([]InteractionDTO, len(rows))
	for i, r := range rows {
		summary := r.Summary
		if actor.Masked() && userAuthoredKinds[r.Kind] {
			summary = MaskText(summary)
		}
		d := InteractionDTO{
			ID: r.ID.String(), PersonID: idStr(r.ContactID), CompanyID: idStr(r.AccountID), Kind: r.Kind,
			Summary: summary, SourceType: r.SourceType, OccurredAt: r.OccurredAt,
		}
		if r.ContactID != nil {
			d.PersonName = pn[*r.ContactID]
		}
		if r.AccountID != nil {
			d.CompanyName = cn[*r.AccountID]
		}
		if r.CreatedBy != nil {
			d.CreatedBy = userNames[*r.CreatedBy]
		}
		out[i] = d
	}
	return out
}

// Timeline returns the interactions of a person or a company, newest first.
func Timeline(db *gorm.DB, actor Actor, entityType string, id uuid.UUID, page, pageSize int) (*Page, error) {
	page, size, offset := pageArgs(page, pageSize)
	col := "contact_id"
	switch entityType {
	case EntityPerson:
		if _, err := loadContact(db, actor.TenantID, id, false); err != nil {
			return nil, err
		}
	case EntityCompany:
		col = "account_id"
		if _, err := loadAccount(db, actor.TenantID, id, false); err != nil {
			return nil, err
		}
	default:
		return nil, invalid("unknown entity type")
	}
	q := clean(db).Model(&models.ProfileInteraction{}).Where(fmt.Sprintf("tenant_id = ? AND %s = ?", col), actor.TenantID, id)
	if DealEntriesVisible != nil {
		// entries of a deal are shown only to people who may see that deal
		if sub := DealEntriesVisible(db, actor); sub != nil {
			q = q.Where("(deal_id IS NULL OR deal_id IN (?))", sub)
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.ProfileInteraction
	if err := q.Order("occurred_at DESC, created_at DESC").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	return &Page{Items: timelineDTOs(db, actor, rows), Total: total, Page: page, PageSize: size}, nil
}

// DealEntriesVisible, when set (by modules/deals), returns a subquery of the ids of
// the deals the actor may see, or nil when they see every deal. Timeline entries
// that belong to other deals are left out of person and company timelines.
var DealEntriesVisible func(db *gorm.DB, actor Actor) *gorm.DB

// DealTimeline returns the entries of one deal, newest first. The caller checks
// that the actor may see the deal.
func DealTimeline(db *gorm.DB, actor Actor, dealID uuid.UUID, page, pageSize int) (*Page, error) {
	page, size, offset := pageArgs(page, pageSize)
	q := clean(db).Model(&models.ProfileInteraction{}).Where("tenant_id = ? AND deal_id = ?", actor.TenantID, dealID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.ProfileInteraction
	if err := q.Order("occurred_at DESC, created_at DESC").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	return &Page{Items: timelineDTOs(db, actor, rows), Total: total, Page: page, PageSize: size}, nil
}
