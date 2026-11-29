package profiles

import (
	"regexp"
	"encoding/json"
	"strings"
)

// MaskChar is the placeholder used in masked values. A value that contains it
// can never be stored: it is certainly a masked value coming back from a client.
const MaskChar = "•"

// Permission codes for ProfileIQ.
const (
	PermView          = "profiles.view"
	PermManage        = "profiles.manage"
	PermMerge         = "profiles.merge"
	PermViewSensitive = "profiles.view_sensitive"
)

// ContainsMask reports whether s carries the mask placeholder.
func ContainsMask(s string) bool { return strings.Contains(s, MaskChar) }

// MaskEmail hides most of an email address: "bwalya@mukuba.example.com" -> "b•••@m•••.com".
func MaskEmail(s string) string {
	if s == "" {
		return ""
	}
	at := strings.LastIndex(s, "@")
	if at <= 0 {
		return strings.Repeat(MaskChar, 4)
	}
	local, domain := s[:at], s[at+1:]
	dot := strings.LastIndex(domain, ".")
	tld := ""
	if dot > 0 {
		tld = domain[dot:]
		domain = domain[:dot]
	}
	return firstRune(local) + strings.Repeat(MaskChar, 3) + "@" + firstRune(domain) + strings.Repeat(MaskChar, 3) + tld
}

// MaskPhone keeps only the last two digits: "+260977123456" -> "••••••••56".
func MaskPhone(s string) string {
	if s == "" {
		return ""
	}
	digits := make([]rune, 0, len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	if len(digits) <= 2 {
		return strings.Repeat(MaskChar, 4)
	}
	return strings.Repeat(MaskChar, 8) + string(digits[len(digits)-2:])
}

// MaskText replaces free text (notes, needs, commitments, summaries) entirely.
func MaskText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.Repeat(MaskChar, 8)
}

func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}

// SensitiveFieldKind says how a profile field is masked.
type SensitiveFieldKind int

const (
	NotSensitive SensitiveFieldKind = iota
	SensitiveEmail
	SensitivePhone
	SensitiveText
)

var (
	reContactEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	// a phone number starts with + or 0 (+260 977 123 456, 0977 123 456, 097.123.4567); amounts never do
	reContactPhone = regexp.MustCompile(`(?:\+|\b0)\d[\d\s\-().]{7,}\d`)
	reLooksDate    = regexp.MustCompile(`\b\d{1,2}[/.\-]\d{1,2}[/.\-]\d{4}\b|\b\d{4}-\d{1,2}-\d{1,2}\b`)
)

// MaskContactDetails hides email addresses and phone numbers inside free text,
// such as a clause of a contract, for people who may not see contact details.
// Amounts and dates are left as they are.
func MaskContactDetails(s string) string {
	if s == "" {
		return s
	}
	s = reContactEmail.ReplaceAllStringFunc(s, MaskEmail)
	return reContactPhone.ReplaceAllStringFunc(s, func(m string) string {
		digits := 0
		for _, r := range m {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits < 9 || reLooksDate.MatchString(m) {
			return m
		}
		return MaskPhone(m)
	})
}

// sensitiveFields lists every person/company field that is masked for viewers
// without profiles.view_sensitive. Names, titles, domains and roles stay visible.
var sensitiveFields = map[string]SensitiveFieldKind{
	"email":            SensitiveEmail,
	"normalized_email": SensitiveEmail,
	"normalized_phone": SensitivePhone,
	"normalized_mobile": SensitivePhone,
	"phone":            SensitivePhone,
	"mobile":           SensitivePhone,
	"linkedin_url":     SensitiveText,
	"linked_in_url":    SensitiveText,
	"notes":            SensitiveText,
	"interests":        SensitiveText,
	"stated_needs":     SensitiveText,
	"commitments":      SensitiveText,
	"background_notes": SensitiveText,
	"reputation_notes": SensitiveText,
	"tax_number":       SensitiveText,
}

// FieldKind returns the masking kind of a profile field name.
func FieldKind(field string) SensitiveFieldKind { return sensitiveFields[field] }

// IsSensitiveField reports whether the field is masked for non-privileged viewers.
func IsSensitiveField(field string) bool { return sensitiveFields[field] != NotSensitive }

// MaskValue masks a value according to its field name.
func MaskValue(field, value string) string {
	switch sensitiveFields[field] {
	case SensitiveEmail:
		return MaskEmail(value)
	case SensitivePhone:
		return MaskPhone(value)
	case SensitiveText:
		return MaskText(value)
	}
	return value
}

// MaskIf masks value for field when mask is true.
func MaskIf(mask bool, field, value string) string {
	if !mask {
		return value
	}
	return MaskValue(field, value)
}

// KeepExisting returns the stored value when a masked viewer submitted a
// placeholder or nothing, so masked values are never saved back on edit.
// The second result reports whether the submitted value should be applied.
func KeepExisting(incoming string) bool {
	return ContainsMask(incoming)
}

// MaskSnapshotJSON redacts a stored merge snapshot for viewers without
// profiles.view_sensitive by dropping every key that names a sensitive field
// anywhere in the document and masking "value" entries of field sources.
func MaskSnapshotJSON(raw string) string {
	var doc interface{}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "{}"
	}
	out, _ := json.Marshal(maskAny(doc))
	return string(out)
}

func maskAny(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		field, _ := t["field"].(string)
		for k, val := range t {
			if IsSensitiveField(k) {
				if s, ok := val.(string); ok {
					t[k] = MaskValue(k, s)
				} else if val != nil {
					t[k] = MaskText("x")
				}
				continue
			}
			if k == "value" && field != "" && IsSensitiveField(field) {
				if s, ok := val.(string); ok {
					t[k] = MaskValue(field, s)
				}
				continue
			}
			if k == "summary" {
				if s, ok := val.(string); ok {
					t[k] = MaskText(s)
				}
				continue
			}
			t[k] = maskAny(val)
		}
		return t
	case []interface{}:
		for i := range t {
			t[i] = maskAny(t[i])
		}
		return t
	}
	return v
}
