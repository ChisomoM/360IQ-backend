// Package captures implements CaptureIQ: getting leads into 360IQ.
//
// Four capture methods (lead form, business card photo, voice debrief, quick
// note) produce a Capture. Form captures are saved straight away; AI captures
// (card, voice, note) land in a review inbox first and reach person and company
// profiles only when a user confirms them. Profiles are written through the
// ProfileIQ module (modules/profiles), never directly, so duplicate matching,
// provenance and precedence rules stay in one place.
package captures

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"backend/modules/profiles"
)

// Capture methods.
const (
	MethodForm  = "FORM"
	MethodCard  = "CARD"
	MethodVoice = "VOICE"
	MethodNote  = "NOTE"
)

// Capture statuses.
const (
	StatusProcessing  = "PROCESSING"   // the AI is working
	StatusNeedsReview = "NEEDS_REVIEW" // waiting in the inbox
	StatusAIFailed    = "AI_FAILED"    // preserved; retry or finish by hand
	StatusConfirmed   = "CONFIRMED"
	StatusRejected    = "REJECTED"
)

// AI statuses.
const (
	AINone        = "NONE"
	AIOK          = "OK"
	AIFailed      = "FAILED"
	AIUnavailable = "UNAVAILABLE"
)

// Permissions.
const (
	PermCreate = "capture.create"
	PermReview = "capture.review"
)

// Errors. The handler maps them to HTTP statuses.
var (
	ErrNotFound    = errors.New("capture not found")
	ErrInvalid     = errors.New("invalid request")
	ErrConflict    = errors.New("conflict")
	ErrForbidden   = errors.New("not allowed")
	ErrUnavailable = errors.New("service unavailable")
)

func invalid(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

func conflict(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, a...))
}

// UserMessage strips the sentinel prefix so an error can be shown to a user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, s := range []error{ErrInvalid, ErrConflict, ErrForbidden, ErrUnavailable, ErrNotFound} {
		msg = strings.TrimPrefix(msg, s.Error()+": ")
	}
	return msg
}

// Entities a field belongs to.
const (
	entPerson  = "PERSON"
	entCompany = "COMPANY"
	entLead    = "LEAD" // about the lead as a whole: signal only
)

// Signal types.
const (
	SigPersonDetail  = "PERSON_DETAIL"
	SigCompanyDetail = "COMPANY_DETAIL"
	SigNeed          = "NEED"
	SigBudget        = "BUDGET"
	SigTimeline      = "TIMELINE"
	SigConnection    = "CONNECTION"
	SigNextStep      = "NEXT_STEP"
	SigNote          = "NOTE"
)

// FieldSpec describes one key the AI (or a user) may set on a capture. This
// list is the only way anything reaches a capture: keys that are not here are
// dropped, whatever the card or the transcript says.
type FieldSpec struct {
	Key        string
	Label      string
	Entity     string // PERSON | COMPANY | LEAD
	Profile    string // profile field it is applied to ("" = signal only)
	Signal     string
	MaxLen     int
	Repeatable bool
	Text       bool // free text: new values are appended to what a profile already has
}

// Fields is the allowed field list, in display order.
var Fields = []FieldSpec{
	{Key: "person_first_name", Label: "First name", Entity: entPerson, Profile: "first_name", Signal: SigPersonDetail, MaxLen: 80},
	{Key: "person_last_name", Label: "Last name", Entity: entPerson, Profile: "last_name", Signal: SigPersonDetail, MaxLen: 80},
	{Key: "person_title", Label: "Job title", Entity: entPerson, Profile: "title", Signal: SigPersonDetail, MaxLen: 120},
	{Key: "person_email", Label: "Email", Entity: entPerson, Profile: "email", Signal: SigPersonDetail, MaxLen: 200},
	{Key: "person_phone", Label: "Phone", Entity: entPerson, Profile: "phone", Signal: SigPersonDetail, MaxLen: 40},
	{Key: "company_name", Label: "Company", Entity: entCompany, Profile: "name", Signal: SigCompanyDetail, MaxLen: 160},
	{Key: "company_website", Label: "Website", Entity: entCompany, Profile: "website", Signal: SigCompanyDetail, MaxLen: 200},
	{Key: "company_phone", Label: "Company phone", Entity: entCompany, Profile: "phone", Signal: SigCompanyDetail, MaxLen: 40},
	{Key: "company_email", Label: "Company email", Entity: entCompany, Profile: "email", Signal: SigCompanyDetail, MaxLen: 200},
	{Key: "company_address", Label: "Address", Entity: entCompany, Profile: "address", Signal: SigCompanyDetail, MaxLen: 300},
	{Key: "need", Label: "Need", Entity: entPerson, Profile: "stated_needs", Signal: SigNeed, MaxLen: 1000, Text: true},
	{Key: "budget", Label: "Budget", Entity: entLead, Signal: SigBudget, MaxLen: 200},
	{Key: "timeline", Label: "Timeline", Entity: entLead, Signal: SigTimeline, MaxLen: 200},
	{Key: "connection", Label: "Connection mentioned", Entity: entLead, Signal: SigConnection, MaxLen: 200, Repeatable: true},
	{Key: "next_step", Label: "Next step", Entity: entPerson, Profile: "commitments", Signal: SigNextStep, MaxLen: 300, Repeatable: true, Text: true},
	{Key: "note", Label: "Note", Entity: entPerson, Profile: "notes", Signal: SigNote, MaxLen: 2000, Text: true},
}

var fieldByKey = func() map[string]FieldSpec {
	m := map[string]FieldSpec{}
	for _, f := range Fields {
		m[f.Key] = f
	}
	return m
}()

// maskProfileField maps a capture key to the ProfileIQ field name whose masking
// rule applies to it. Lead-level keys are free text.
func maskProfileField(spec FieldSpec) string {
	if spec.Profile != "" && spec.Entity != entCompany {
		return spec.Profile
	}
	if spec.Entity == entCompany {
		return spec.Profile // phone and email are masked, name, website and address are not
	}
	return "notes" // budget, timeline, connection: free text
}

// MaskedValue hides a value the way ProfileIQ would for a viewer without profiles.view_sensitive.
func MaskedValue(key, value string) string {
	spec, ok := fieldByKey[key]
	if !ok {
		return profiles.MaskText(value)
	}
	return profiles.MaskValue(maskProfileField(spec), value)
}

func keyIsSensitive(key string) bool {
	spec, ok := fieldByKey[key]
	if !ok {
		return true
	}
	return profiles.IsSensitiveField(maskProfileField(spec))
}

// cleanValue trims a value, removes control characters, enforces the length
// limit and rejects the mask placeholder. It returns "" for unusable values.
func cleanValue(spec FieldSpec, v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r) || r == utf8.RuneError:
			continue
		default:
			b.WriteRune(r)
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if profiles.ContainsMask(s) {
		return ""
	}
	if utf8.RuneCountInString(s) > spec.MaxLen {
		s = string([]rune(s)[:spec.MaxLen])
	}
	return strings.TrimSpace(s)
}

// sensitiveTopics matches the categories CaptureIQ must never extract. The
// prompt tells the model to omit them; this is the second line of defence for
// free text the model returns anyway. Whole values that match are dropped.
var sensitiveTopics = regexp.MustCompile(`(?i)\b(race|racial|racist|ethnic\w*|tribe|tribal|tribes|religio\w*|church|mosque|christian|muslim|islam\w*|hindu\w*|jewish|catholic|atheis\w*|gender|transgender|sexual\w*|gay|lesbian|pregnan\w*|disabilit\w*|disabled|illness|disease|diagnos\w*|hiv|aids|cancer|diabet\w*|medical condition|health condition|political\w*|politician|party member|ruling party|opposition party|voted|voting for)\b`)

// containsSensitiveTopic reports whether free text names a protected category.
func containsSensitiveTopic(s string) bool { return sensitiveTopics.MatchString(s) }
