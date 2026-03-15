package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// AIClient is the provider-agnostic interface for language model completions.
type AIClient interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

// DocumentSummary holds the structured result of a summarise operation.
type DocumentSummary struct {
	Summary   string   `json:"summary"`
	KeyPoints []string `json:"key_points"`
	DocType   string   `json:"doc_type"`
	Language  string   `json:"language"`
}

// DocumentAnalysis holds the structured result of an analyse operation.
type DocumentAnalysis struct {
	Insights    string   `json:"insights"`
	Themes      []string `json:"themes"`
	Entities    []string `json:"entities"`
	Sentiment   string   `json:"sentiment"` // positive | neutral | negative
	ActionItems []string `json:"action_items"`
}

// AIService wraps an AIClient with domain-oriented document intelligence methods.
type AIService struct {
	client AIClient
}

func NewAIService(client AIClient) *AIService {
	return &AIService{client: client}
}

// maxInputRunes is the character limit sent to the model (~3 000 words, safe for all supported providers).
const maxInputRunes = 12000

func truncateText(text string) string {
	if utf8.RuneCountInString(text) <= maxInputRunes {
		return text
	}
	return string([]rune(text)[:maxInputRunes]) + "\n[... text truncated for length ...]"
}

// Summarize asks the AI to produce a structured summary of the document text.
func (s *AIService) Summarize(ctx context.Context, text, docTitle, docType string) (*DocumentSummary, error) {
	prompt := fmt.Sprintf(`You are a document intelligence assistant for a university document management system.
Analyse the following document and return ONLY a JSON object with these exact fields:
- "summary": a concise 2-4 sentence summary
- "key_points": an array of 3-7 key takeaways
- "doc_type": the detected document type (e.g. "policy", "report", "memo", "minutes", "financial", "academic")
- "language": the primary language (e.g. "English")

Do NOT wrap the JSON in markdown code fences.

Document Title: %s
Document Type hint: %s

Document Content:
%s`, docTitle, docType, truncateText(text))

	raw, err := s.client.Complete(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("AI summarize: %w", err)
	}

	var result DocumentSummary
	if err := json.Unmarshal([]byte(extractJSON(raw)), &result); err != nil {
		// Graceful fallback: return raw text as the summary
		return &DocumentSummary{
			Summary:   raw,
			KeyPoints: []string{},
			DocType:   docType,
			Language:  "Unknown",
		}, nil
	}
	return &result, nil
}

// Analyze asks the AI to extract deeper insights from the document text.
func (s *AIService) Analyze(ctx context.Context, text, docTitle, docType string) (*DocumentAnalysis, error) {
	prompt := fmt.Sprintf(`You are a document intelligence assistant for a university document management system.
Analyse the following document and return ONLY a JSON object with these exact fields:
- "insights": a paragraph of analytical observations
- "themes": an array of main themes or topics
- "entities": an array of notable entities (people, departments, dates, monetary amounts)
- "sentiment": overall tone — exactly one of "positive", "neutral", or "negative"
- "action_items": an array of any decisions, tasks, or follow-up actions found

Do NOT wrap the JSON in markdown code fences.

Document Title: %s
Document Type hint: %s

Document Content:
%s`, docTitle, docType, truncateText(text))

	raw, err := s.client.Complete(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("AI analyze: %w", err)
	}

	var result DocumentAnalysis
	if err := json.Unmarshal([]byte(extractJSON(raw)), &result); err != nil {
		return &DocumentAnalysis{
			Insights:    raw,
			Themes:      []string{},
			Entities:    []string{},
			Sentiment:   "neutral",
			ActionItems: []string{},
		}, nil
	}
	return &result, nil
}

// extractJSON strips markdown code fences that some models wrap JSON responses in.
func extractJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}
	return strings.TrimSpace(raw)
}
