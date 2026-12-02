package tools

import (
	"errors"
	"strings"

	"backend/modules/agents"
)

// SocialDomains are blocked for web_search and web_fetch. The API matches
// subdomains, so "facebook.com" also blocks "m.facebook.com". The runner adds
// its own social list to every block list as well; this list is a superset.
var SocialDomains = []string{
	"facebook.com", "fb.com", "instagram.com", "threads.net", "twitter.com", "x.com",
	"tiktok.com", "linkedin.com", "reddit.com", "snapchat.com", "pinterest.com",
	"youtube.com", "tumblr.com", "bsky.app", "mastodon.social", "vk.com", "weibo.com",
	"whatsapp.com", "telegram.org", "t.me",
}

// maxDomains is the most domains one list may hold (API limit).
const maxDomains = 64

// WebAccess returns settings for the server tools web_search and web_fetch
// with social media blocked, plus any extra domains to block. Set it as
// Definition.Web together with Budget.MaxSearches and Budget.MaxFetches: the
// runner passes the remaining budget as max_uses on every turn.
func WebAccess(extraBlocked ...string) *agents.WebAccess {
	return &agents.WebAccess{BlockedDomains: mergeDomains(SocialDomains, extraBlocked)}
}

// SocialSearchAccess lets web_search return social media results (titles and
// links), while web_fetch still never reads a social media page.
func SocialSearchAccess() *agents.WebAccess {
	return &agents.WebAccess{SocialSearch: true}
}

// LinkedInSearchAccess is WebAccess, except that web_search may return LinkedIn
// results, so a published profile address can be found. web_fetch still never
// reads LinkedIn or any other social media page.
func LinkedInSearchAccess() *agents.WebAccess {
	var blocked []string
	for _, d := range SocialDomains {
		if d != "linkedin.com" {
			blocked = append(blocked, d)
		}
	}
	return &agents.WebAccess{SocialSearch: true, BlockedDomains: blocked}
}

// WebAccessOnly returns settings that limit the web tools to the given
// domains. The API takes an allow list or a block list, never both, so social
// domains (and their subdomains) are removed from the allow list here.
func WebAccessOnly(allowed ...string) (*agents.WebAccess, error) {
	var keep []string
	for _, d := range mergeDomains(nil, allowed) {
		if !isSocial(d) {
			keep = append(keep, d)
		}
	}
	if len(keep) == 0 {
		return nil, errors.New("tools: the web allow list has no domains left after removing social media")
	}
	if len(keep) > maxDomains {
		return nil, errors.New("tools: the web allow list has more than 64 domains")
	}
	return &agents.WebAccess{AllowedDomains: keep}, nil
}

// IsSocialDomain reports whether a host is a blocked social media domain or a
// subdomain of one.
func IsSocialDomain(host string) bool { return isSocial(normDomain(host)) }

func isSocial(d string) bool {
	for _, s := range SocialDomains {
		if d == s || strings.HasSuffix(d, "."+s) {
			return true
		}
	}
	return false
}

func normDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	return strings.TrimPrefix(strings.TrimSuffix(d, "."), "www.")
}

func mergeDomains(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range [][]string{a, b} {
		for _, d := range list {
			d = normDomain(d)
			if d != "" && !seen[d] && len(out) < maxDomains {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}
