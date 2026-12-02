package tools

import (
	"context"
	"fmt"
	"strings"

	"backend/modules/proposals"

	"gorm.io/gorm"
)

// CheckQuotes checks the quotes of checked evidence (from CheckEvidence)
// against the stored source text, the way proposals.Service does for
// proposals:
//   - a quote whose source text is stored but does not contain it is a
//     problem (msg is set, the claim must be rejected);
//   - a quote whose source has no readable text (a search result, an
//     unreadable page) cannot be checked and is accepted unverified.
//
// verified is true when at least one quote was found in its source text and
// none was missing. sources are the proposal service's source texts.
func CheckQuotes(ctx context.Context, db *gorm.DB, tenantID string, sources []proposals.SourceText, evidence []proposals.Evidence) (verified bool, msg string, err error) {
	for i, ev := range evidence {
		if strings.TrimSpace(ev.Quote) == "" {
			continue
		}
		text, ok, err := sourceText(ctx, db, tenantID, sources, ev)
		if err != nil {
			return false, "", fmt.Errorf("tools: source text for evidence %d: %w", i+1, err)
		}
		if !ok {
			continue
		}
		if !proposals.QuoteFound(text, ev.Quote) {
			return false, fmt.Sprintf("Evidence %d: the quote was not found in the stored text of that source. Copy the words exactly as the page or document writes them.", i+1), nil
		}
		verified = true
	}
	return verified, "", nil
}

// sourceText asks each source in turn; the first that has the text wins.
func sourceText(ctx context.Context, db *gorm.DB, tenantID string, sources []proposals.SourceText, ev proposals.Evidence) (string, bool, error) {
	for _, src := range sources {
		if src == nil {
			continue
		}
		text, ok, err := src.Text(ctx, db, tenantID, ev)
		if err != nil {
			return "", false, err
		}
		if ok {
			return text, true, nil
		}
	}
	return "", false, nil
}
