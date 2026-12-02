package research

// Published work contact details (research.contact): the work email, work phone
// and LinkedIn profile of a person, or the email and phone of the company.
//
// Code, not the model, enforces that nothing is guessed. An email or phone
// number is accepted only when it stands in the quote of a page read with
// web_fetch in the same run, or of a document, and in the stored text of that
// source. A profile address is accepted only when a web tool returned it in the
// same run. Seeing and deciding these suggestions needs profiles.view_sensitive.
//
// Error messages and run log summaries made here never repeat a contact detail.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Names of the contact proposal.
const (
	TypeContact = "research.contact"
	ToolContact = "propose_contact"
)

// Content limits of a contact.
const (
	maxEmailRunes = 254
	maxPhoneRunes = 40
	// a telephone number has at most 15 digits, plus a written trunk zero
	minPhoneDigits = 7
	maxPhoneDigits = 16
)

// How the runner stores web results (see modules/agents/runner_web.go).
const (
	contactWebStep   = "SERVER_TOOL"
	contactFetchName = "web_fetch"
	contactMaxSteps  = 1000 // web steps read for one check
)

// ContactContent is the content of a research.contact proposal. Empty strings
// mean "not known". Both names empty means a contact of the company itself.
type ContactContent struct {
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	JobTitle   string `json:"job_title"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	ProfileURL string `json:"profile_url"`
	Note       string `json:"note"`
}

// readContact decodes content strictly and trims every value.
func readContact(raw json.RawMessage) (ContactContent, error) {
	var c ContactContent
	if err := decodeStrict(raw, &c); err != nil {
		return c, err
	}
	for _, v := range []*string{&c.FirstName, &c.LastName, &c.JobTitle, &c.Email, &c.Phone, &c.ProfileURL, &c.Note} {
		*v = strings.TrimSpace(*v)
	}
	return c, nil
}

// company reports whether the contact is the company's own.
func (c ContactContent) company() bool { return c.FirstName == "" && c.LastName == "" }

func (c ContactContent) validate() error {
	for _, f := range []struct {
		name, v string
		max     int
	}{{"first_name", c.FirstName, maxNameRunes}, {"last_name", c.LastName, maxNameRunes}, {"job_title", c.JobTitle, maxShortRunes},
		{"email", c.Email, maxEmailRunes}, {"phone", c.Phone, maxPhoneRunes}, {"profile_url", c.ProfileURL, maxShortRunes},
		{"note", c.Note, maxNoteRunes}} {
		if err := checkText(f.name, f.v, f.max, false); err != nil {
			return err
		}
	}
	// names and titles are shown to people who may not see contact details
	for _, v := range []string{c.FirstName, c.LastName, c.JobTitle} {
		if holdsContactDetail(v) {
			return errors.New("names and titles must not contain email addresses, phone numbers or web addresses")
		}
	}
	if c.Email == "" && c.Phone == "" && c.ProfileURL == "" {
		return errors.New("at least one of email, phone or profile_url is required")
	}
	if c.company() && c.ProfileURL != "" {
		return errors.New("profile_url belongs to a person: give the person's name, or leave profile_url empty for a company contact")
	}
	if c.Email != "" && !validEmail(c.Email) {
		return errors.New("email must be one email address, such as name@example.com, or empty")
	}
	if c.Phone != "" && !validPhone(c.Phone) {
		return errors.New("phone must be one telephone number, or empty")
	}
	if c.ProfileURL != "" && !isLinkedInURL(c.ProfileURL) {
		return errors.New("profile_url must be a linkedin.com web address, or empty")
	}
	return nil
}

func holdsContactDetail(v string) bool {
	low := strings.ToLower(v)
	if strings.Contains(low, "@") || strings.Contains(low, "://") || strings.Contains(low, "linkedin.com") {
		return true
	}
	return len(digitsOf(v)) >= minPhoneDigits
}

func validEmail(s string) bool {
	n := profiles.NormalizeEmail(s)
	if n == "" || !strings.EqualFold(n, s) || strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	return strings.Contains(profiles.EmailDomain(n), ".")
}

var phoneShape = regexp.MustCompile(`^\(?\+?[0-9\p{Z}\p{Pd}().]+$`)

func validPhone(s string) bool {
	n := len(digitsOf(s))
	return phoneShape.MatchString(s) && n >= minPhoneDigits && n <= maxPhoneDigits && profiles.NormalizePhone(s) != ""
}

func isLinkedInURL(s string) bool {
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || (!strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http")) {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host != "linkedin.com" && !strings.HasSuffix(host, ".linkedin.com") {
		return false
	}
	return strings.Trim(u.Path, "/") != ""
}

// ---- the tool ----

// contactTool is the propose tool with the no-guessing rules in front of it. It
// embeds the propose tool, so it keeps its name, schema and PROPOSE class.
type contactTool struct {
	agents.Tool
	// documents holds the proposal service whose sources give document text;
	// nil means a document quote cannot be checked and so does not count.
	documents *proposals.Service
}

// newContactTool builds propose_contact. Proposing needs no permission beyond
// the agent definition's: seeing and deciding does (see contactHook).
func newContactTool(creator tools.ProposalCreator) (agents.Tool, error) {
	inner, err := tools.NewProposeTool(tools.ProposeSpec{
		Type: TypeContact, Name: ToolContact, Feature: Feature, SubjectKind: SubjectAccount, SubjectFromRun: true, PersonalData: true,
		Description: "Suggest published work contact details: a person's work email, work phone or LinkedIn profile (give the name), " +
			"or the company's own email and phone (leave first_name and last_name empty). Record only details published for work. " +
			"Never record home addresses or personal numbers. A shared address such as info@ belongs to the company, not to a person. " +
			"Never guess an address or build one from a name or a pattern. Each email address and phone number must appear, written the " +
			"same way, in a quote from a page you read with web_fetch in this run, or from a document. profile_url must be a linkedin.com " +
			"address that a web tool returned in this run. Give at least one of email, phone or profile_url.",
		ContentSchema: sObject(map[string]any{
			"first_name":  sString("First name as the source writes it, or empty string for a company contact."),
			"last_name":   sString("Last name as the source writes it, or empty string for a company contact."),
			"job_title":   sString("Job title at the company, or empty string."),
			"email":       sString("Published work email address, copied from the quote, or empty string."),
			"phone":       sString("Published work phone number, written as in the quote, or empty string."),
			"profile_url": sString("The person's linkedin.com address exactly as a web tool returned it, or empty string."),
			"note":        sString("One sentence on where the details were found, or empty string."),
		}),
		Fingerprint: tools.FingerprintFields("first_name", "last_name", "email", "phone", "profile_url"),
	}, creator)
	if err != nil {
		return nil, err
	}
	t := &contactTool{Tool: inner}
	t.documents, _ = creator.(*proposals.Service)
	return t, nil
}

// contactInput is the input of the propose tool.
type contactInput struct {
	SubjectID        string                `json:"subject_id,omitempty"`
	Summary          string                `json:"summary"`
	Content          json.RawMessage       `json:"content"`
	Confidence       *float64              `json:"confidence"`
	ConfidenceReason string                `json:"confidence_reason"`
	Evidence         []tools.EvidenceInput `json:"evidence"`
}

func refuseContact(msg, summary string) agents.ToolResult {
	return agents.ToolResult{Content: msg, IsError: true, Summary: ToolContact + ": " + summary}
}

// Call checks the contact against what the run really read, then hands it to
// the propose tool. The input is written out again from the checked values, so
// what is stored is exactly what was checked.
func (t *contactTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if tc.DB == nil || tc.Actor.UserID == uuid.Nil || strings.TrimSpace(tc.Actor.TenantID) == "" {
		return agents.ToolResult{}, errors.New("research: the contact tool needs a database session and a starting user")
	}
	var in contactInput
	if err := decodeStrict(input, &in); err != nil {
		return refuseContact("The input does not match the tool schema. Send every field of the schema and no others.", "invalid input"), nil
	}
	c, err := readContact(in.Content)
	if err != nil {
		return refuseContact("The content does not have the expected fields. Send every field of the schema and no others.", "invalid input"), nil
	}
	if err := c.validate(); err != nil {
		return refuseContact("The contact was not accepted: "+err.Error()+". Fix it and call again, or drop the claim.", "rejected"), nil
	}
	if len(in.Evidence) > proposals.MaxEvidence {
		return refuseContact(fmt.Sprintf("At most %d pieces of evidence are allowed.", proposals.MaxEvidence), "too much evidence"), nil
	}
	problems, err := t.unsupported(ctx, tc, c, in.Evidence)
	if err != nil {
		return agents.ToolResult{}, err
	}
	if len(problems) > 0 {
		return refuseContact("The contact was not accepted. "+strings.Join(problems, " ")+" Fix it and call again, or drop the claim.",
			"contact detail not found in a source"), nil
	}
	if in.Content, err = json.Marshal(c); err != nil {
		return agents.ToolResult{}, err
	}
	checked, err := json.Marshal(in)
	if err != nil {
		return agents.ToolResult{}, err
	}
	return t.Tool.Call(ctx, tc, checked)
}

// unsupported lists, for the model, the contact details that the run's sources
// do not bear out.
func (t *contactTool) unsupported(ctx context.Context, tc agents.ToolContext, c ContactContent, evidence []tools.EvidenceInput) ([]string, error) {
	db := tc.DB.WithContext(ctx)
	fetched, returned, err := contactWebSources(db, tc)
	if err != nil {
		return nil, err
	}
	emailFound, phoneFound := c.Email == "", c.Phone == ""
	phone := digitsOf(c.Phone)
	for _, e := range evidence {
		if emailFound && phoneFound {
			break
		}
		quote := strings.TrimSpace(e.Quote)
		if !(c.Email != "" && containsEmail(quote, c.Email)) && !(phone != "" && containsPhone(quote, phone)) {
			continue
		}
		text, ok, err := t.sourceText(ctx, db, tc, e, fetched)
		if err != nil {
			return nil, err
		}
		if !ok || !proposals.QuoteFound(text, quote) {
			continue
		}
		// the source itself must hold the whole detail: a quote may start in the
		// middle of a longer address or number
		if c.Email != "" && containsEmail(quote, c.Email) && containsEmail(text, c.Email) {
			emailFound = true
		}
		if phone != "" && containsPhone(quote, phone) && containsPhone(text, phone) {
			phoneFound = true
		}
	}

	const where = " must appear, written the same way, in the quote of a cited page that you read with web_fetch in this run, " +
		"or of a cited document, and that quote must be copied from the source text. Search results do not count. "
	var out []string
	if !emailFound {
		out = append(out, "The email address"+where+"Read the page with web_fetch and quote the words that show the address, or send email as an empty string.")
	}
	if !phoneFound {
		out = append(out, "The phone number"+where+"Read the page with web_fetch and quote the words that show the number, or send phone as an empty string.")
	}
	if c.ProfileURL != "" && !returned[contactURLKey(c.ProfileURL)] {
		out = append(out, "profile_url must be an address that web_search or web_fetch returned in this run. "+
			"Copy it exactly from a result, or send profile_url as an empty string. Never build an address from a name.")
	}
	return out, nil
}

// sourceText returns the stored text of a cited source that may carry contact
// details: a page fetched in this run, or a document the starting user may open.
func (t *contactTool) sourceText(ctx context.Context, db *gorm.DB, tc agents.ToolContext, e tools.EvidenceInput,
	fetched map[string]proposals.Evidence) (string, bool, error) {
	switch e.Kind {
	case proposals.EvidenceWeb:
		page, ok := fetched[contactURLKey(e.URL)]
		if !ok {
			return "", false, nil
		}
		return proposals.StepSource{}.Text(ctx, db, tc.Actor.TenantID, page)
	case proposals.EvidenceDocument:
		if t.documents == nil {
			return "", false, nil
		}
		// access is checked before any text is read, so a refusal says nothing
		// about a document the starting user may not open
		checked, msg, err := tools.CheckEvidence(clean(db), tc, []string{proposals.EvidenceDocument}, []tools.EvidenceInput{e})
		if err != nil || msg != "" || len(checked) != 1 {
			return "", false, err
		}
		for _, src := range t.documents.Sources {
			if src == nil {
				continue
			}
			text, ok, err := src.Text(ctx, db, tc.Actor.TenantID, checked[0])
			if err != nil || ok {
				return text, ok, err
			}
		}
	}
	return "", false, nil
}

// contactWebSources reads the web results of the run: the pages fetched with
// web_fetch (the newest fetch of each, with its step), and every address any web
// tool returned.
func contactWebSources(db *gorm.DB, tc agents.ToolContext) (fetched map[string]proposals.Evidence, returned map[string]bool, err error) {
	fetched, returned = map[string]proposals.Evidence{}, map[string]bool{}
	if tc.RunID == uuid.Nil {
		return fetched, returned, nil
	}
	var steps []models.AgentStep
	if err := clean(db).Select("id", "name", "sources", "seq").
		Where("tenant_id = ? AND run_id = ? AND kind = ? AND is_error = ?", tc.Actor.TenantID, tc.RunID, contactWebStep, false).
		Order("seq DESC").Limit(contactMaxSteps).Find(&steps).Error; err != nil {
		return nil, nil, err
	}
	for _, s := range steps {
		var evs []proposals.Evidence
		if json.Unmarshal([]byte(s.Sources), &evs) != nil {
			continue
		}
		for _, ev := range evs {
			if ev.Kind != proposals.EvidenceWeb || ev.URL == "" {
				continue
			}
			k := contactURLKey(ev.URL)
			returned[k] = true
			if _, seen := fetched[k]; seen || s.Name != contactFetchName {
				continue
			}
			id := s.ID
			ev.StepID = &id
			fetched[k] = ev
		}
	}
	return fetched, returned, nil
}

// contactURLKey makes two spellings of one address compare equal, as the
// propose tools do: scheme and host case, a trailing slash and the fragment do
// not matter.
func contactURLKey(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), ""
	return u.String()
}

// ---- finding a detail in text ----

var (
	contactDashes = strings.NewReplacer("‐", "-", "‑", "-", "‒", "-", "–", "-", "−", "-")
	// a run of digits with the separators telephone numbers are written with
	phoneRun   = regexp.MustCompile(`[0-9](?:[0-9\s\p{Z}\p{Pd}\x{2212}().]*[0-9])?`)
	digitGroup = regexp.MustCompile(`[0-9]+`)
)

// quoteParts splits text at every ellipsis, so a detail is never put together
// from two separate places.
func quoteParts(s string) []string {
	return strings.Split(strings.ReplaceAll(s, "…", "..."), "...")
}

// containsEmail reports whether text holds the address as a whole, ignoring
// case: "banda@x.com" is not found inside "chipo.banda@x.com".
func containsEmail(text, email string) bool {
	want := contactDashes.Replace(strings.ToLower(strings.TrimSpace(email)))
	if want == "" {
		return false
	}
	for _, part := range quoteParts(contactDashes.Replace(strings.ToLower(text))) {
		for from := 0; ; {
			i := strings.Index(part[from:], want)
			if i < 0 {
				break
			}
			start := from + i
			if addressStarts(part[:start]) && addressEnds(part[start+len(want):]) {
				return true
			}
			from = start + 1
		}
	}
	return false
}

func letterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func addressStarts(before string) bool {
	if before == "" {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(before)
	return !letterOrDigit(r) && !strings.ContainsRune("._%+-", r)
}

func addressEnds(after string) bool {
	if after == "" {
		return true
	}
	r, n := utf8.DecodeRuneInString(after)
	if r == '.' { // the end of a sentence, unless the domain goes on
		next, _ := utf8.DecodeRuneInString(after[n:])
		return n == len(after) || !letterOrDigit(next)
	}
	return !letterOrDigit(r) && !strings.ContainsRune("-_@", r)
}

// containsPhone reports whether text holds a number with exactly these digits,
// made of whole digit groups: part of a longer group does not count.
func containsPhone(text, digits string) bool {
	if digits == "" {
		return false
	}
	for _, part := range quoteParts(text) {
		for _, run := range phoneRun.FindAllString(part, -1) {
			groups := digitGroup.FindAllString(run, -1)
			for i := range groups {
				got := ""
				for j := i; j < len(groups) && len(got) < len(digits); j++ {
					got += groups[j]
				}
				if got == digits {
					return true
				}
			}
		}
	}
	return false
}

func digitsOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- approval ----

// contactHook applies an approved contact. Contact details are sensitive, so
// only people with profiles.view_sensitive may see and decide the suggestion.
// It writes no lead signal: signals are visible to people who may not see them.
type contactHook struct{}

var _ proposals.ApprovalHook = contactHook{}

func (contactHook) Type() string       { return TypeContact }
func (contactHook) Permission() string { return profiles.PermViewSensitive }

func (contactHook) Validate(raw json.RawMessage) error {
	c, err := readContact(raw)
	if err != nil {
		return err
	}
	return c.validate()
}

// Apply fills the empty contact fields of the company, or finds or creates the
// person, links them to the company and fills their empty fields. A recorded
// value is kept, and the research value is stored next to it as an alternative.
func (contactHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	c, err := readContact(final)
	if err != nil {
		return err
	}
	if err := c.validate(); err != nil {
		return err
	}
	// the company row is locked for update when the company itself is changed
	companyID, err := companyOf(tx, actor, p, !c.company())
	if err != nil {
		return err
	}
	src := profiles.SourceInput{Type: profiles.SourceResearch, Ref: p.ID.String(), Status: profiles.StatusConfirmed, FillOnly: true}
	if c.company() {
		_, err := profiles.SaveFieldValues(tx, actor, profiles.EntityCompany, companyID,
			filled(profiles.FieldInput{Field: "email", Value: c.Email}, profiles.FieldInput{Field: "phone", Value: c.Phone}), src)
		if errors.Is(err, profiles.ErrNotFound) {
			return errCompanyGone
		}
		return err
	}

	cands, err := personCandidates(tx, actor.TenantID, c.FirstName, c.LastName, companyID)
	if err != nil {
		return err
	}
	var match *personCandidate
	switch {
	case len(cands) == 0:
	case len(cands) == 1 && cands[0].certain:
		match = &cands[0]
	default:
		names := []string{}
		for i, cand := range cands {
			if i >= 3 {
				break
			}
			names = append(names, cand.label)
		}
		return conflictf("This person may already be in your records: %s. Nothing was saved. Check the people on the company page, add the contact details to the right person there, then deny this suggestion.", strings.Join(names, "; "))
	}
	if err := checkContactOwner(tx, actor.TenantID, c, companyID, match); err != nil {
		return err
	}

	if match == nil {
		// the matching above has already decided that this is a new person
		create := src
		create.FillOnly = false
		_, err := profiles.CreatePerson(tx, actor, profiles.PersonInput{
			FirstName: c.FirstName, LastName: c.LastName, Title: c.JobTitle, Email: c.Email, Phone: c.Phone,
			LinkedInURL: c.ProfileURL, CompanyID: &companyID,
		}, profiles.CreateOptions{ConfirmCreate: true, Source: create})
		return err
	}
	if _, err := profiles.SaveFieldValues(tx, actor, profiles.EntityPerson, match.id, filled(
		profiles.FieldInput{Field: "title", Value: c.JobTitle}, profiles.FieldInput{Field: "email", Value: c.Email},
		profiles.FieldInput{Field: "phone", Value: c.Phone}, profiles.FieldInput{Field: "linkedin_url", Value: c.ProfileURL},
	), src); err != nil {
		return err
	}
	return dateLink(tx, actor, match.linkID, match.linkStart, match.linkTitle, nil, c.JobTitle)
}

// filled keeps the values that are not empty.
func filled(values ...profiles.FieldInput) []profiles.FieldInput {
	return slices.DeleteFunc(values, func(v profiles.FieldInput) bool { return v.Value == "" })
}

// checkContactOwner stops an approval that would give one person's details to
// another: a personal email address that a different record already has or, for
// a new person, a record whose email or phone and name both fit. A shared
// address (info@) or a shared switchboard number under another name is allowed.
// The reviewer holds profiles.view_sensitive, so contact details may be matched.
func checkContactOwner(tx *gorm.DB, tenantID string, c ContactContent, companyID uuid.UUID, match *personCandidate) error {
	if c.Email == "" && c.Phone == "" {
		return nil
	}
	in := profiles.PersonMatchInput{FirstName: c.FirstName, LastName: c.LastName, Email: c.Email, Phone: c.Phone, CompanyID: &companyID}
	if match != nil {
		in.ExcludeID = &match.id
	}
	m, err := profiles.MatchPerson(tx, tenantID, in)
	if err != nil {
		return err
	}
	personal := c.Email != "" && !profiles.IsRoleMailbox(profiles.NormalizeEmail(c.Email))
	names := []string{}
	for _, cand := range m.Candidates {
		sameEmail := personal && slices.Contains(cand.Reasons, profiles.ReasonEmail)
		if len(names) < 3 && (sameEmail || (match == nil && cand.Level == profiles.MatchStrong)) {
			name := cand.Name
			if cand.CompanyName != "" {
				name += " (" + cand.CompanyName + ")"
			}
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return conflictf("These contact details may belong to someone already in your records: %s. Nothing was saved. Check that record. Then remove the detail from this suggestion and approve it, or deny the suggestion.", strings.Join(names, "; "))
}
