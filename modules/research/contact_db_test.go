package research

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/agents"
	"backend/modules/captures"
	"backend/modules/docknow"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	ctPage    = "https://mukuba.example.com/contact"
	ctProfile = "https://zm.linkedin.com/in/chipo-banda"
	ctText    = "Contact us. Chipo Banda, Finance Director, chipo.banda@mukuba.example.com, +260 977 555 001. " +
		"Switchboard 0212 220 000, info@mukuba.example.com. Our founders have been mining since 1998."
)

type ctFiles map[string][]byte

func (f ctFiles) Read(_ context.Context, tenantID, path string) ([]byte, error) {
	b, ok := f[tenantID+"/"+path]
	if !ok {
		return nil, errors.New("no such file")
	}
	return b, nil
}

type ctEnv struct {
	t        *testing.T
	db       *gorm.DB
	tenant   string
	starter  models.User // runs the research; no profiles.view_sensitive
	reviewer models.User // profiles.view_sensitive
	props    *proposals.Service
	docs     *docknow.Service
	files    ctFiles
	tool     agents.Tool
	company  uuid.UUID
	run      uuid.UUID
	seq      int
}

func ctSetup(t *testing.T) *ctEnv {
	t.Helper()
	db := testdb.New(t)
	for name, err := range map[string]error{
		"profiles": profiles.Migrate(db, nil), "docknow": docknow.Migrate(db), "proposals": proposals.Migrate(db),
		"captures": captures.Migrate(db), "runs": db.AutoMigrate(&models.AgentRun{}, &models.AgentStep{}),
	} {
		if err != nil {
			t.Fatalf("migrate %s: %v", name, err)
		}
	}
	e := &ctEnv{t: t, db: db, tenant: uuid.NewString(), files: ctFiles{}}
	e.starter = testdb.User(t, db, e.tenant, "user")
	e.reviewer = testdb.User(t, db, e.tenant, "manager")
	e.docs = &docknow.Service{Files: e.files}
	e.props = &proposals.Service{
		Sources: []proposals.SourceText{proposals.SourcesByKind{proposals.EvidenceWeb: proposals.StepSource{}, proposals.EvidenceDocument: e.docs}},
		HasPermission: func(_ *gorm.DB, uid uuid.UUID, code string) (bool, error) {
			return uid == e.reviewer.ID && code == profiles.PermViewSensitive, nil
		},
	}
	e.props.RegisterHook(contactHook{})
	var err error
	if e.tool, err = newContactTool(e.props); err != nil {
		t.Fatal(err)
	}
	co, err := profiles.CreateCompany(db, e.system(), profiles.CompanyInput{Name: "Mukuba Mining Ltd", Website: "https://mukuba.example.com", Phone: "+260212000111"},
		profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatal(err)
	}
	e.company = co.ID
	e.run = e.newRun()
	e.fetch(e.run, ctPage, ctText)
	e.search(e.run, ctProfile, "https://news.example.com/mukuba")
	return e
}

func (e *ctEnv) system() profiles.Actor {
	return profiles.Actor{UserID: e.reviewer.ID, TenantID: e.tenant, CanSeeSensitive: true, User: &e.reviewer}
}

// approver is the actor as the proposals handler builds it.
func (e *ctEnv) approver() profiles.Actor {
	u := e.reviewer
	return profiles.Actor{UserID: u.ID, TenantID: e.tenant, User: &u}
}

func (e *ctEnv) newRun() uuid.UUID {
	e.t.Helper()
	id := e.company
	run := models.AgentRun{TenantBaseModel: models.TenantBaseModel{TenantID: e.tenant}, Agent: "research.people", Feature: Feature,
		Status: "RUNNING", StartedBy: e.starter.ID, SubjectKind: SubjectAccount, SubjectID: &id, Spent: "{}", Budget: "{}"}
	if err := e.db.Create(&run).Error; err != nil {
		e.t.Fatal(err)
	}
	return run.ID
}

func (e *ctEnv) step(run uuid.UUID, name string, response any, urls ...string) {
	e.t.Helper()
	raw, err := json.Marshal(response)
	if err != nil {
		e.t.Fatal(err)
	}
	evs := []proposals.Evidence{}
	for _, u := range urls {
		evs = append(evs, proposals.Evidence{Kind: proposals.EvidenceWeb, URL: u})
	}
	src, _ := json.Marshal(evs)
	e.seq++
	s := models.AgentStep{TenantBaseModel: models.TenantBaseModel{TenantID: e.tenant}, RunID: run, Seq: e.seq, Kind: "SERVER_TOOL", Name: name,
		Request: "{}", Response: string(raw), Sources: string(src), At: time.Now()}
	if err := e.db.Create(&s).Error; err != nil {
		e.t.Fatal(err)
	}
}

func (e *ctEnv) fetchSource(run uuid.UUID, url string, source map[string]any) {
	e.step(run, "web_fetch", map[string]any{"type": "web_fetch_tool_result", "content": map[string]any{"type": "web_fetch_result", "url": url,
		"content": map[string]any{"type": "document", "title": "Contact", "source": source}}}, url)
}

func (e *ctEnv) fetch(run uuid.UUID, url, text string) {
	e.fetchSource(run, url, map[string]any{"type": "text", "media_type": "text/plain", "data": text})
}

// search stores a search result, whose page text is not readable.
func (e *ctEnv) search(run uuid.UUID, urls ...string) {
	items := []any{}
	for _, u := range urls {
		items = append(items, map[string]any{"type": "web_search_result", "url": u, "title": "Result", "encrypted_content": "xyz"})
	}
	e.step(run, "web_search", map[string]any{"type": "web_search_tool_result", "content": items}, urls...)
}

func ctContent(first, last, email, phone, profile string) map[string]any {
	return map[string]any{"first_name": first, "last_name": last, "job_title": "", "email": email, "phone": phone, "profile_url": profile, "note": ""}
}

func ctWeb(url, quote string) map[string]any {
	return map[string]any{"kind": "WEB", "url": url, "document_id": "", "page": 0, "field": "", "quote": quote}
}

func ctDoc(id uuid.UUID, quote string) map[string]any {
	return map[string]any{"kind": "DOCUMENT", "url": "", "document_id": id.String(), "page": 1, "field": "", "quote": quote}
}

func ctInput(content any, evidence ...map[string]any) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"summary": "Published work contact", "content": content, "confidence": 0.7,
		"confidence_reason": "The company page lists it.", "evidence": evidence})
	return b
}

func (e *ctEnv) call(run uuid.UUID, input json.RawMessage) agents.ToolResult {
	e.t.Helper()
	u := e.starter
	res, err := e.tool.Call(context.Background(), agents.ToolContext{
		DB: e.db.Session(&gorm.Session{NewDB: true}), Actor: profiles.Actor{UserID: u.ID, TenantID: e.tenant, User: &u},
		RunID: run, Agent: "research.people", Model: "claude-test", Now: time.Now(),
	}, input)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *ctEnv) proposalCount() int64 {
	e.t.Helper()
	var n int64
	if err := e.db.Model(&models.Proposal{}).Where("tenant_id = ?", e.tenant).Count(&n).Error; err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestContactToolRefusesGuesses(t *testing.T) {
	e := ctSetup(t)
	const email, phone = "chipo.banda@mukuba.example.com", "+260 977 555 001"
	quote := "chipo.banda@mukuba.example.com, +260 977 555 001"

	otherRun := e.newRun()
	e.fetch(otherRun, "https://other.example.com/team", "mutale.phiri@mukuba.example.com")
	e.fetchSource(e.run, "https://mukuba.example.com/staff.pdf", map[string]any{"type": "base64", "media_type": "application/pdf", "data": "JVBERi0="})

	refused := []struct {
		name  string
		input json.RawMessage
	}{
		{"email not in the quote", ctInput(ctContent("Chipo", "Banda", email, "", ""), ctWeb(ctPage, "Chipo Banda, Finance Director"))},
		{"email built from a pattern", ctInput(ctContent("Mutale", "Phiri", "mutale.phiri@mukuba.example.com", "", ""),
			ctWeb(ctPage, "mutale.phiri@mukuba.example.com"))},
		{"shortened address", ctInput(ctContent("Joe", "Banda", "banda@mukuba.example.com", "", ""), ctWeb(ctPage, "banda@mukuba.example.com"))},
		{"search result only", ctInput(ctContent("Chipo", "Banda", email, "", ""), ctWeb("https://news.example.com/mukuba", quote))},
		{"page of another run", ctInput(ctContent("Mutale", "Phiri", "mutale.phiri@mukuba.example.com", "", ""),
			ctWeb("https://other.example.com/team", "mutale.phiri@mukuba.example.com"))},
		{"fetched page without readable text", ctInput(ctContent("Chipo", "Banda", email, "", ""),
			ctWeb("https://mukuba.example.com/staff.pdf", quote))},
		{"no quote", ctInput(ctContent("Chipo", "Banda", email, "", ""), ctWeb(ctPage, ""))},
		{"country code added", ctInput(ctContent("", "", "", "+260212220000", ""), ctWeb(ctPage, "Switchboard 0212 220 000"))},
		{"number put together", ctInput(ctContent("Chipo", "Banda", "", "+260 977 555 000", ""), ctWeb(ctPage, "+260 977 555 ... 000"))},
		{"one detail of two unsupported", ctInput(ctContent("Chipo", "Banda", email, "+260 966 000 111", ""), ctWeb(ctPage, quote))},
		{"profile built from the name", ctInput(ctContent("Chipo", "Banda", "", "", "https://www.linkedin.com/in/chipobanda"), ctWeb(ctPage, "Chipo Banda"))},
		{"profile of another site", ctInput(ctContent("Chipo", "Banda", "", "", "https://news.example.com/mukuba"), ctWeb(ctPage, "Chipo Banda"))},
		{"company contact with a profile", ctInput(ctContent("", "", "", "", ctProfile), ctWeb(ctProfile, ""))},
		{"nothing to record", ctInput(ctContent("Chipo", "Banda", "", "", ""), ctWeb(ctPage, "Chipo Banda"))},
		{"unknown content key", ctInput(map[string]any{"email": email, "home_address": "x"}, ctWeb(ctPage, quote))},
	}
	for _, c := range refused {
		res := e.call(e.run, c.input)
		if !res.IsError || len(res.ProposalIDs) != 0 {
			t.Errorf("%s was accepted: %s", c.name, res.Content)
		}
		for _, secret := range []string{"banda@", "phiri@", "555", "220", "linkedin.com/in"} {
			if strings.Contains(res.Summary, secret) || strings.Contains(res.Content, secret) {
				t.Errorf("%s: the refusal repeats a contact detail: %s | %s", c.name, res.Summary, res.Content)
			}
		}
	}
	if n := e.proposalCount(); n != 0 {
		t.Fatalf("refused calls stored %d proposals", n)
	}

	// published details, with the email in another case and the number spaced differently
	res := e.call(e.run, ctInput(ctContent("Chipo", "Banda", "Chipo.Banda@Mukuba.example.com", "+260977 555001", ctProfile),
		ctWeb(ctProfile, ""), ctWeb(ctPage, quote)))
	if res.IsError || len(res.ProposalIDs) != 1 {
		t.Fatalf("published contact refused: %s", res.Content)
	}
	var p models.Proposal
	if err := e.db.Where("id = ?", res.ProposalIDs[0]).Take(&p).Error; err != nil {
		t.Fatal(err)
	}
	if p.Type != TypeContact || p.Feature != Feature || p.SubjectKind != SubjectAccount || p.SubjectID == nil || *p.SubjectID != e.company {
		t.Fatalf("proposal: %+v", p)
	}
	if strings.Contains(res.Summary, "555") || strings.Contains(strings.ToLower(res.Summary), "banda@") {
		t.Fatalf("summary: %s", res.Summary)
	}
	// only a profile address needs no quote
	res = e.call(e.run, ctInput(ctContent("Mutale", "Phiri", "", "", ctProfile+"/"), ctWeb(ctProfile, "")))
	if res.IsError {
		t.Fatalf("profile from a search result: %s", res.Content)
	}
	// the company's own switchboard
	res = e.call(e.run, ctInput(ctContent("", "", "info@mukuba.example.com", "0212 220 000", ""),
		ctWeb(ctPage, "Switchboard 0212 220 000, info@mukuba.example.com")))
	if res.IsError {
		t.Fatalf("company contact: %s", res.Content)
	}
}

// What is checked is what is stored, even when a key is written twice in
// different cases.
func TestContactToolStoresOnlyCheckedValues(t *testing.T) {
	e := ctSetup(t)
	input := json.RawMessage(`{"summary":"Contact","content":{"first_name":"Chipo","last_name":"Banda","job_title":"","email":"made.up@mukuba.example.com",` +
		`"Email":"chipo.banda@mukuba.example.com","phone":"","profile_url":"","note":""},"confidence":0.5,"confidence_reason":"Company page.",` +
		`"evidence":[{"kind":"WEB","url":"` + ctPage + `","document_id":"","page":0,"field":"","quote":"chipo.banda@mukuba.example.com"}]}`)
	res := e.call(e.run, input)
	if res.IsError || len(res.ProposalIDs) != 1 {
		t.Fatalf("call: %s", res.Content)
	}
	var p models.Proposal
	if err := e.db.Where("id = ?", res.ProposalIDs[0]).Take(&p).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Content, "made.up") || !strings.Contains(p.Content, "chipo.banda@") {
		t.Fatalf("stored content: %s", p.Content)
	}
}

func TestContactToolDocumentEvidence(t *testing.T) {
	e := ctSetup(t)
	mk := func(title, visibility, path, text string) models.Document {
		d := models.Document{TenantBaseModel: models.TenantBaseModel{TenantID: e.tenant}, OwnerID: e.reviewer.ID, CreatedByID: e.reviewer.ID,
			Title: title, DocumentType: "report", FilePath: path, FileName: path, VisibilityLevel: visibility, Status: "active", Version: 1}
		if err := e.db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
		e.files[e.tenant+"/"+path] = []byte(text)
		if err := e.docs.EnsureExtracted(context.Background(), e.db, profiles.Actor{TenantID: e.tenant}, d.ID); err != nil {
			t.Fatal(err)
		}
		return d
	}
	open := mk("Tender", "public", "documents/tender.txt", "Contact person: mutale.phiri@mukuba.example.com, 0966 111 222.")
	closed := mk("Board memo", "restricted", "documents/memo.txt", "Private: secret.person@mukuba.example.com")

	res := e.call(e.run, ctInput(ctContent("Secret", "Person", "secret.person@mukuba.example.com", "", ""),
		ctDoc(closed.ID, "secret.person@mukuba.example.com")))
	if !res.IsError {
		t.Fatalf("a document the starting user may not open: %s", res.Content)
	}
	res = e.call(e.run, ctInput(ctContent("Mutale", "Phiri", "mutale.phiri@mukuba.example.com", "0966 999 999", ""),
		ctDoc(open.ID, "mutale.phiri@mukuba.example.com, 0966 999 999")))
	if !res.IsError || e.proposalCount() != 0 {
		t.Fatalf("a quote that is not in the document: %s", res.Content)
	}
	res = e.call(e.run, ctInput(ctContent("Mutale", "Phiri", "mutale.phiri@mukuba.example.com", "0966 111 222", ""),
		ctDoc(open.ID, "mutale.phiri@mukuba.example.com, 0966 111 222")))
	if res.IsError || len(res.ProposalIDs) != 1 {
		t.Fatalf("document evidence: %s", res.Content)
	}
}

func (e *ctEnv) propose(content map[string]any) uuid.UUID {
	e.t.Helper()
	raw, _ := json.Marshal(content)
	id := e.company
	p, err := e.props.Create(context.Background(), e.db, e.tenant, proposals.NewProposal{
		Type: TypeContact, Feature: Feature, SubjectKind: SubjectAccount, SubjectID: &id, Fingerprint: uuid.NewString(),
		Summary: "Work contact", Content: raw, Confidence: 0.6, ConfidenceReason: "Company page.",
		Evidence: []proposals.Evidence{{Kind: proposals.EvidenceWeb, URL: ctPage}},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

func (e *ctEnv) approve(id uuid.UUID) error {
	_, err := e.props.Approve(e.db, e.approver(), id, nil, "")
	return err
}

func (e *ctEnv) person(first, last, email, phone string, link bool) uuid.UUID {
	e.t.Helper()
	in := profiles.PersonInput{FirstName: first, LastName: last, Email: email, Phone: phone}
	if link {
		in.CompanyID = &e.company
	}
	res, err := profiles.CreatePerson(e.db, e.system(), in, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return res.ID
}

func (e *ctEnv) contact(id uuid.UUID) models.Contact {
	e.t.Helper()
	var c models.Contact
	if err := e.db.Where("id = ?", id).Take(&c).Error; err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *ctEnv) rows(model any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.Model(model).Where("tenant_id = ?", e.tenant).Count(&n).Error; err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestContactApprovalNewPerson(t *testing.T) {
	e := ctSetup(t)
	content := ctContent("Chipo", "Banda", "chipo.banda@mukuba.example.com", "+260 977 555 001", ctProfile)
	content["job_title"] = "Finance Director"
	id := e.propose(content)

	if _, err := e.props.Approve(e.db, profiles.Actor{UserID: e.starter.ID, TenantID: e.tenant, User: &e.starter}, id, nil, ""); !errors.Is(err, proposals.ErrForbidden) {
		t.Fatalf("without profiles.view_sensitive: %v", err)
	}
	if err := e.approve(id); err != nil {
		t.Fatal(err)
	}
	var c models.Contact
	if err := e.db.Where("tenant_id = ? AND last_name = ?", e.tenant, "Banda").Take(&c).Error; err != nil {
		t.Fatal(err)
	}
	if c.Email != "chipo.banda@mukuba.example.com" || c.Phone != "+260 977 555 001" || c.LinkedInURL != ctProfile || c.JobTitle != "Finance Director" {
		t.Fatalf("person: %+v", c)
	}
	var links int64
	e.db.Model(&models.PersonCompanyLink{}).Where("contact_id = ? AND account_id = ? AND end_date IS NULL", c.ID, e.company).Count(&links)
	if links != 1 {
		t.Fatalf("links: %d", links)
	}
	var sourced int64
	e.db.Model(&models.ProfileFieldValue{}).Where("entity_id = ? AND field IN ? AND source_type = ? AND source_ref = ? AND is_current",
		c.ID, []string{"email", "phone", "linkedin_url"}, profiles.SourceResearch, id.String()).Count(&sourced)
	if sourced != 3 {
		t.Fatalf("sourced values: %d", sourced)
	}
	if n := e.rows(&models.LeadSignal{}); n != 0 {
		t.Fatalf("a contact must write no signal: %d", n)
	}
}

func TestContactApprovalFillsOnlyEmptyFields(t *testing.T) {
	e := ctSetup(t)
	known := e.person("Chipo", "Banda", "chipo@old.example.com", "", true)
	people := e.rows(&models.Contact{})
	if err := e.approve(e.propose(ctContent("Chipo", "Banda", "chipo.banda@mukuba.example.com", "+260 977 555 001", ctProfile))); err != nil {
		t.Fatal(err)
	}
	c := e.contact(known)
	if c.Email != "chipo@old.example.com" || c.Phone != "+260 977 555 001" || c.LinkedInURL != ctProfile {
		t.Fatalf("person: %+v", c)
	}
	if e.rows(&models.Contact{}) != people || e.rows(&models.LeadSignal{}) != 0 {
		t.Fatal("no new person and no signal expected")
	}
	// the research value is kept next to the recorded one
	var alt int64
	e.db.Model(&models.ProfileFieldValue{}).Where("entity_id = ? AND field = ? AND value = ? AND NOT is_current",
		known, "email", "chipo.banda@mukuba.example.com").Count(&alt)
	if alt != 1 {
		t.Fatalf("alternative values: %d", alt)
	}
}

func TestContactApprovalRefusesUncertainMatches(t *testing.T) {
	e := ctSetup(t)
	// same name, not linked to this company
	elsewhere := e.person("Mutale", "Phiri", "", "", false)
	// owner of a personal address
	owner := e.person("Bwalya", "Mwansa", "bm@mukuba.example.com", "", true)
	people := e.rows(&models.Contact{})

	for name, content := range map[string]map[string]any{
		"uncertain name":           ctContent("Mutale", "Phiri", "mutale@mukuba.example.com", "", ""),
		"someone else's own email": ctContent("Joseph", "Tembo", "bm@mukuba.example.com", "", ""),
	} {
		id := e.propose(content)
		err := e.approve(id)
		if !errors.Is(err, profiles.ErrConflict) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), "@") {
			t.Errorf("%s: the message repeats a contact detail: %v", name, err)
		}
		var p models.Proposal
		if e.db.Where("id = ?", id).Take(&p).Error != nil || p.Status != proposals.StatusProposed {
			t.Errorf("%s: the suggestion must stay open: %s", name, p.Status)
		}
	}
	if e.rows(&models.Contact{}) != people || e.contact(elsewhere).Email != "" || e.contact(owner).Email != "bm@mukuba.example.com" {
		t.Fatal("nothing may be saved by a refused approval")
	}

	// a switchboard number and a shared address already on another record do not block
	e.person("Grace", "Zulu", "info@mukuba.example.com", "0212 220 000", true)
	if err := e.approve(e.propose(ctContent("Peter", "Sakala", "info@mukuba.example.com", "0212 220 000", ""))); err != nil {
		t.Fatalf("shared details: %v", err)
	}
}

func TestContactApprovalCompany(t *testing.T) {
	e := ctSetup(t)
	people := e.rows(&models.Contact{})
	id := e.propose(ctContent("", "", "info@mukuba.example.com", "0212 220 000", ""))
	if err := e.approve(id); err != nil {
		t.Fatal(err)
	}
	var a models.Account
	if err := e.db.Where("id = ?", e.company).Take(&a).Error; err != nil {
		t.Fatal(err)
	}
	if a.Email != "info@mukuba.example.com" || a.Phone != "+260212000111" {
		t.Fatalf("company: email %q phone %q (the recorded phone is kept)", a.Email, a.Phone)
	}
	if e.rows(&models.Contact{}) != people || e.rows(&models.LeadSignal{}) != 0 {
		t.Fatal("a company contact creates no person and no signal")
	}
}
