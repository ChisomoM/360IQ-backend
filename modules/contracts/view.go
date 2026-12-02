package contracts

import (
	"sort"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// stageMessages say in plain words why a file could not be read.
var stageMessages = map[string]string{
	"AI_UNAVAILABLE":   "Reading files is not set up here, so enter the terms by hand.",
	"FILE_UNAVAILABLE": "The file could not be opened from storage. Try reading it again, or enter the terms by hand.",
	"DOCUMENT_MISSING": "The document of this contract was not found.",
	"FILE_TYPE":        "This file type cannot be read. Upload a PDF or Word file, or enter the terms by hand.",
	"SCAN_TOO_LARGE":   "The scan is larger than 15 MB and cannot be read. Enter the terms by hand.",
	"SCAN_FAILED":      "The scanned pages could not be read. Try again, or enter the terms by hand.",
	"NO_TEXT":          "No text was found in the file. Enter the terms by hand.",
	"AI_FAILED":        "The terms could not be read this time. Try again, or enter them by hand.",
	"SAVE_FAILED":      "The terms were read but could not be saved. Try again.",
	"TIMEOUT":          "Reading the file took too long. Try again, or enter the terms by hand.",
	"INTERNAL":         "Something went wrong while reading the file. Try again, or enter the terms by hand.",
}

// ---- masking personal data inside contract text ----

// maskText hides email addresses and phone numbers in contract text from
// people who may not see contact details (profiles.MaskContactDetails).
func maskText(mask bool, s string) string {
	if !mask {
		return s
	}
	return profiles.MaskContactDetails(s)
}

// ---- views ----

// TermView is a term as the review screen shows it.
type TermView struct {
	ID              string     `json:"id"`
	Key             string     `json:"key"`
	Label           string     `json:"label"`
	Kind            string     `json:"kind"`
	Source          string     `json:"source"`
	Value           string     `json:"value"`
	AIValue         string     `json:"ai_value"`
	UserValue       string     `json:"user_value"`
	Quote           string     `json:"quote"`
	Page            int        `json:"page"`
	Clause          string     `json:"clause"`
	Citation        string     `json:"citation"`
	Confidence      float64    `json:"confidence"`
	Uncertain       bool       `json:"uncertain"`
	UncertainReason string     `json:"uncertain_reason"`
	QuoteFound      bool       `json:"quote_found"`
	Review          string     `json:"review"`
	Counts          bool       `json:"counts"`
	ReviewedBy      string     `json:"reviewed_by"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
}

// Ref is an id and a name.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ContractView is a contract in the list and on its page.
type ContractView struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	Company         Ref        `json:"company"`
	DocumentID      string     `json:"document_id"`
	DocumentTitle   string     `json:"document_title"`
	FileName        string     `json:"file_name"`
	DealID          string     `json:"deal_id"`
	DealRef         *string    `json:"deal_ref"` // the linked deal's id; deal_id holds its reference or a typed id
	Deal            *DealLink  `json:"deal,omitempty"`
	Stage           string     `json:"stage"`
	StageMessage    string     `json:"stage_message,omitempty"`
	ReadMethod      string     `json:"read_method"`
	PageCount       int        `json:"page_count"`
	NewerVersion    bool       `json:"newer_version"`
	Status          string     `json:"status"`
	StatusLabel     string     `json:"status_label"`
	StartDate       *string    `json:"start_date"`
	TermStart       *string    `json:"term_start"`
	EndDate         *string    `json:"end_date"`
	NoticeDeadline  *string    `json:"notice_deadline"`
	NextKeyDate     *string    `json:"next_key_date"`
	NextKeyKind     string     `json:"next_key_kind"`
	DatesConfirmed  bool       `json:"dates_confirmed"`
	EndWorkedOut    bool       `json:"end_worked_out"`
	Renewed         bool       `json:"renewed"`
	RenewalType     string     `json:"renewal_type"`
	NoticePeriod    string     `json:"notice_period"`
	ContractValue   string     `json:"contract_value"`
	PendingCount    int        `json:"pending_count"`
	UncertainCount  int        `json:"uncertain_count"`
	CreatedAt       time.Time  `json:"created_at"`
	ReadFinishedAt  *time.Time `json:"read_finished_at"`
	Terms           []TermView `json:"terms,omitempty"`
	Signers         []Ref      `json:"signers,omitempty"`
	FileHash        string     `json:"file_hash,omitempty"`
	DocumentVersion int        `json:"document_version,omitempty"`
	// SignedDate is the confirmed signing date (from 360IQ e-signature or typed); nil while unsigned.
	SignedDate *string `json:"signed_date"`
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func (s *Service) view(c models.Contract, doc *models.Document, company string, terms []models.ContractTerm, mask bool) ContractView {
	k := ComputeDates(terms, s.Now())
	hasTerms := false
	pending, uncertain := 0, 0
	for _, t := range terms {
		if _, _, counts := Effective(t); counts {
			hasTerms = true
		}
		if t.Review == ReviewPending {
			pending++
			if t.Uncertain {
				uncertain++
			}
		}
	}
	status := Status(c, k, hasTerms, s.Now())
	v := ContractView{
		ID: c.ID.String(), Title: c.Title, Company: Ref{c.AccountID.String(), company}, DocumentID: c.DocumentID.String(),
		DealID: c.DealID, DealRef: dateIDStr(c.DealRef), Stage: c.Stage, ReadMethod: c.ReadMethod, PageCount: c.PageCount,
		Status: status, StatusLabel: StatusLabels[status],
		StartDate: dateStr(k.Start), TermStart: dateStr(k.TermStart), EndDate: dateStr(k.End), NoticeDeadline: dateStr(k.NoticeDeadline), NextKeyDate: dateStr(k.Next),
		NextKeyKind: k.NextKind, DatesConfirmed: k.Confirmed, EndWorkedOut: k.EndWorkedOut, Renewed: k.Renewed, RenewalType: k.Renewal,
		PendingCount: pending, UncertainCount: uncertain, CreatedAt: c.CreatedAt, ReadFinishedAt: c.ReadFinishedAt,
	}
	if k.Notice != nil {
		v.NoticePeriod = k.Notice.String()
	}
	if val, _, ok := pick(terms, "contract_value"); ok {
		v.ContractValue = val
	}
	if c.Stage == StageFailed {
		v.StageMessage = stageMessages[c.StageError]
		if v.StageMessage == "" {
			v.StageMessage = stageMessages["INTERNAL"]
		}
	}
	if doc != nil {
		v.DocumentTitle, v.FileName = doc.Title, doc.FileName
		v.NewerVersion = c.Stage == StageDone && doc.Version > c.DocumentVersion
	}
	if val, confirmed, ok := pick(terms, TermSignedDate); ok && confirmed {
		v.SignedDate = &val
	}
	return v
}

func termView(t models.ContractTerm, reviewer string, mask bool) TermView {
	spec, _ := Spec(t.Key)
	v, _, counts := Effective(t)
	// dates, lengths, amounts and renewal types hold no contact details; only free text is masked
	maskValue := mask && spec.Kind == KindText
	return TermView{
		ID: t.ID.String(), Key: t.Key, Label: spec.Label, Kind: spec.Kind, Source: t.Source,
		Value: maskText(maskValue, v), AIValue: maskText(maskValue, t.AIValue), UserValue: maskText(maskValue, t.UserValue),
		Quote: maskText(mask, t.Quote), Page: t.Page, Clause: t.Clause, Citation: pageLabel(t.Page, t.Clause),
		Confidence: t.Confidence, Uncertain: t.Uncertain, UncertainReason: t.UncertainReason, QuoteFound: t.QuoteFound,
		Review: t.Review, Counts: counts, ReviewedBy: reviewer, ReviewedAt: t.ReviewedAt,
	}
}

// DealLink is the deal a contract is linked to, as far as the viewer may see it.
type DealLink struct {
	ID        string `json:"id"`
	Reference string `json:"reference"`
	Title     string `json:"title"`
	Visible   bool   `json:"visible"`
}

func dateIDStr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

// dealLink names the linked deal; its title only for people who may see the deal.
func (s *Service) dealLink(db *gorm.DB, actor profiles.Actor, id *uuid.UUID) *DealLink {
	if id == nil || s.Deals == nil {
		return nil
	}
	d, found := s.Deals.Lookup(db, actor, *id)
	if !found {
		return nil
	}
	l := &DealLink{ID: d.ID.String(), Reference: d.Reference}
	if d.Visible {
		l.Title, l.Visible = d.Title, true
	}
	return l
}

// Detail returns a contract with its terms and signers, and records the view.
func (s *Service) Detail(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*ContractView, error) {
	return s.DetailFor(db, actor, id, true)
}

// DetailFor is Detail; recordView is false for refreshes (polling, the answer to a change),
// so only a person opening the contract is recorded as a view.
func (s *Service) DetailFor(db *gorm.DB, actor profiles.Actor, id uuid.UUID, recordView bool) (*ContractView, error) {
	c, doc, err := s.Open(db, actor, id)
	if err != nil {
		return nil, err
	}
	terms, err := loadTerms(db, actor.TenantID, c.ID)
	if err != nil {
		return nil, err
	}
	var company models.Account
	clean(db).Select("name").Where("tenant_id = ? AND id = ?", actor.TenantID, c.AccountID).First(&company)
	v := s.view(*c, doc, company.Name, terms, actor.Masked())
	v.FileHash, v.DocumentVersion = c.FileHash, c.DocumentVersion
	v.Deal = s.dealLink(db, actor, c.DealRef)
	names := map[uuid.UUID]string{}
	for _, t := range terms {
		if t.ReviewedBy != nil {
			if _, ok := names[*t.ReviewedBy]; !ok {
				var u models.User
				if clean(db).Select("first_name", "last_name").Where("tenant_id = ? AND id = ?", actor.TenantID, *t.ReviewedBy).First(&u).Error == nil {
					names[*t.ReviewedBy] = strings.TrimSpace(u.FirstName + " " + u.LastName)
				}
			}
		}
	}
	// terms in the order of the term list, then in the order they were read
	order := map[string]int{}
	for i, t := range Terms {
		order[t.Key] = i
	}
	sort.SliceStable(terms, func(i, j int) bool { return order[terms[i].Key] < order[terms[j].Key] })
	v.Terms = make([]TermView, 0, len(terms))
	for _, t := range terms {
		name := ""
		if t.ReviewedBy != nil {
			name = names[*t.ReviewedBy]
		}
		v.Terms = append(v.Terms, termView(t, name, actor.Masked()))
	}
	var signers []models.ContractSigner
	clean(db).Where("tenant_id = ? AND contract_id = ?", actor.TenantID, c.ID).Find(&signers)
	v.Signers = []Ref{}
	seen := map[uuid.UUID]bool{}
	for _, sg := range signers {
		if seen[sg.ContactID] {
			continue
		}
		seen[sg.ContactID] = true
		var p models.Contact
		if clean(db).Select("id", "first_name", "last_name").Where("tenant_id = ? AND id = ?", actor.TenantID, sg.ContactID).First(&p).Error == nil {
			v.Signers = append(v.Signers, Ref{p.ID.String(), strings.TrimSpace(p.FirstName + " " + p.LastName)})
		}
	}
	if recordView {
		// GET requests are not logged by the audit middleware, so a view is recorded here
		_ = audit(db, actor, "CONTRACT_VIEW", c.ID, nil)
	}
	return &v, nil
}

// ListFilter narrows the contract list.
type ListFilter struct {
	CompanyID *uuid.UUID
	Status    string
	Query     string
}

// List returns the contracts the actor may open, soonest key date first.
func (s *Service) List(db *gorm.DB, actor profiles.Actor, f ListFilter) ([]ContractView, error) {
	q := clean(db).Where("tenant_id = ?", actor.TenantID)
	if f.CompanyID != nil {
		q = q.Where("account_id = ?", *f.CompanyID)
	}
	if t := strings.TrimSpace(f.Query); t != "" {
		q = q.Where("title ILIKE ?", "%"+strings.NewReplacer("%", `\%`, "_", `\_`).Replace(t)+"%")
	}
	var list []models.Contract
	if err := q.Order("next_key_date ASC NULLS LAST, created_at DESC").Limit(1000).Find(&list).Error; err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return []ContractView{}, nil
	}
	ids := make([]uuid.UUID, 0, len(list))
	docIDs := make([]uuid.UUID, 0, len(list))
	accIDs := make([]uuid.UUID, 0, len(list))
	for _, c := range list {
		ids, docIDs, accIDs = append(ids, c.ID), append(docIDs, c.DocumentID), append(accIDs, c.AccountID)
	}
	var docs []models.Document
	clean(db).Where("tenant_id = ? AND id IN ?", actor.TenantID, docIDs).Find(&docs)
	docByID := map[uuid.UUID]*models.Document{}
	for i := range docs {
		docByID[docs[i].ID] = &docs[i]
	}
	var accs []models.Account
	clean(db).Select("id", "name").Where("tenant_id = ? AND id IN ?", actor.TenantID, accIDs).Find(&accs)
	accName := map[uuid.UUID]string{}
	for _, a := range accs {
		accName[a.ID] = a.Name
	}
	var terms []models.ContractTerm
	clean(db).Where("tenant_id = ? AND contract_id IN ?", actor.TenantID, ids).Find(&terms)
	byContract := map[uuid.UUID][]models.ContractTerm{}
	for _, t := range terms {
		byContract[t.ContractID] = append(byContract[t.ContractID], t)
	}
	out := []ContractView{}
	for _, c := range list {
		doc := docByID[c.DocumentID]
		if doc == nil || actor.User == nil || !services.CanAccessDocument(clean(db), actor.User, doc) {
			continue
		}
		v := s.view(c, doc, accName[c.AccountID], byContract[c.ID], actor.Masked())
		if f.Status != "" && v.Status != f.Status {
			continue
		}
		out = append(out, v)
	}
	// soonest next key date first; contracts with none (expired, no dates) last
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].NextKeyDate, out[j].NextKeyDate
		switch {
		case a != nil && b != nil:
			return *a < *b
		case a != nil:
			return true
		case b != nil:
			return false
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}
