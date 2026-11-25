package profiles

import (
	"net/mail"
	"net/url"
	"strings"
	"unicode"
)

// NormalizeEmail lowercases and trims an email address. It returns "" when the
// input is not a plausible single address.
func NormalizeEmail(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "mailto:")
	if s == "" {
		return ""
	}
	addr, err := mail.ParseAddress(s)
	if err != nil {
		return ""
	}
	out := strings.ToLower(addr.Address)
	at := strings.LastIndex(out, "@")
	if at <= 0 || at == len(out)-1 {
		return ""
	}
	return out
}

// EmailDomain returns the domain part of an email address ("" when invalid).
func EmailDomain(email string) string {
	e := NormalizeEmail(email)
	if e == "" {
		return ""
	}
	return e[strings.LastIndex(e, "@")+1:]
}

// NormalizePhone converts a phone number to a canonical +<digits> form.
// Zambian numbers written as 0977..., 260977..., +260 977... or 977... (nine
// digits) all become +260977.... Other numbers are kept only when written with
// an international prefix (+ or 00). Returns "" when fewer than 7 digits.
func NormalizePhone(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	plus := strings.HasPrefix(s, "+")
	if plus {
		s = strings.ReplaceAll(s, "(0)", "") // "+260 (0)211 ..." writes the trunk zero that is dropped abroad
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) < 7 {
		return ""
	}
	switch {
	case plus:
		if strings.HasPrefix(d, "2600") && len(d) == 13 {
			return "+260" + d[4:] // "+260 0211 ..." keeps the trunk zero that is dropped abroad
		}
		return "+" + d
	case strings.HasPrefix(d, "00") && len(d) > 9:
		return "+" + d[2:]
	case strings.HasPrefix(d, "260") && len(d) == 12:
		return "+" + d
	case strings.HasPrefix(d, "0") && len(d) == 10:
		return "+260" + d[1:]
	case len(d) == 9 && d[0] != '0':
		return "+260" + d
	}
	return d // ambiguous local format; still comparable against itself
}

var companySuffixes = map[string]bool{
	"ltd": true, "limited": true, "plc": true, "inc": true, "incorporated": true,
	"llc": true, "llp": true, "lp": true, "corp": true, "corporation": true,
	"co": true, "company": true, "pty": true, "gmbh": true, "sa": true, "ag": true,
	"bv": true, "nv": true, "sarl": true, "pvt": true, "private": true, "public": true,
	"holdings": false, // meaningful, keep
}

func asciiFold(r rune) rune {
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å':
		return 'a'
	case 'ç':
		return 'c'
	case 'è', 'é', 'ê', 'ë':
		return 'e'
	case 'ì', 'í', 'î', 'ï':
		return 'i'
	case 'ñ':
		return 'n'
	case 'ò', 'ó', 'ô', 'õ', 'ö':
		return 'o'
	case 'ù', 'ú', 'û', 'ü':
		return 'u'
	}
	return r
}

// tokens lowercases, folds accents, replaces punctuation with spaces and splits.
func tokens(s string) []string {
	s = strings.ToLower(strings.ReplaceAll(s, "&", " and "))
	var b strings.Builder
	for _, r := range s {
		r = asciiFold(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return strings.Fields(b.String())
}

// NormalizeCompanyName lowercases, strips punctuation and corporate suffixes
// (Ltd, Limited, Plc, Inc...) and a leading "the".
func NormalizeCompanyName(s string) string {
	t := tokens(s)
	if len(t) > 1 && t[0] == "the" {
		t = t[1:]
	}
	for len(t) > 1 && companySuffixes[t[len(t)-1]] {
		t = t[:len(t)-1]
	}
	return strings.Join(t, " ")
}

var personTitles = map[string]bool{
	"mr": true, "mrs": true, "ms": true, "miss": true, "dr": true, "prof": true,
	"eng": true, "hon": true, "sir": true, "madam": true, "rev": true,
}

// NormalizePersonName returns lowercase name tokens (titles removed) sorted
// alphabetically, so "Mwansa, Bwalya" and "Bwalya Mwansa" compare equal.
func NormalizePersonName(first, last string) string {
	var t []string
	for _, tok := range tokens(first + " " + last) {
		if !personTitles[tok] {
			t = append(t, tok)
		}
	}
	sortStrings(t)
	return strings.Join(t, " ")
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// NormalizeDomain extracts a bare lowercase host from a URL, host or email.
func NormalizeDomain(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "@") && !strings.Contains(s, "://") {
		s = s[strings.LastIndex(s, "@")+1:]
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	h := strings.TrimPrefix(u.Hostname(), "www.")
	h = strings.TrimSuffix(h, ".")
	if !strings.Contains(h, ".") {
		return ""
	}
	return h
}

var freeMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "yahoo.com": true, "yahoo.co.uk": true,
	"ymail.com": true, "rocketmail.com": true, "hotmail.com": true, "hotmail.co.uk": true,
	"outlook.com": true, "live.com": true, "msn.com": true, "aol.com": true,
	"icloud.com": true, "me.com": true, "mac.com": true, "proton.me": true,
	"protonmail.com": true, "mail.com": true, "gmx.com": true, "yandex.com": true,
	"zoho.com": true,
}

// IsFreeMailDomain reports whether the domain is a public mailbox provider and
// therefore says nothing about which company someone works for.
func IsFreeMailDomain(d string) bool { return freeMailDomains[strings.ToLower(d)] }

// CompanyDomain returns the usable company domain for a website or email, or ""
// for free-mail domains.
func CompanyDomain(s string) string {
	d := NormalizeDomain(s)
	if d == "" || IsFreeMailDomain(d) {
		return ""
	}
	return d
}

// NameSimilarity returns a 0..1 score combining token overlap and edit distance.
// Inputs should already be normalised.
func NameSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	ta, tb := strings.Fields(a), strings.Fields(b)
	set := map[string]bool{}
	for _, t := range ta {
		set[t] = true
	}
	inter := 0
	seen := map[string]bool{}
	for _, t := range tb {
		if set[t] && !seen[t] {
			inter++
			seen[t] = true
		}
	}
	union := len(set)
	for _, t := range tb {
		if !set[t] {
			union++
			set[t] = true
		}
	}
	jaccard := float64(inter) / float64(union)
	lev := 1 - float64(levenshtein(a, b))/float64(maxInt(len([]rune(a)), len([]rune(b))))
	if lev < 0 {
		lev = 0
	}
	if jaccard > lev {
		return jaccard
	}
	return lev
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = minInt(minInt(cur[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
