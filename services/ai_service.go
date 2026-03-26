package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"
)

// AIClient is the provider-agnostic interface for language model completions.
type AIClient interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

// FallbackClient tries the primary client first; on any error it falls back to the secondary.
type FallbackClient struct {
	primary   AIClient
	secondary AIClient
}

func NewFallbackClient(primary, secondary AIClient) *FallbackClient {
	return &FallbackClient{primary: primary, secondary: secondary}
}

func (f *FallbackClient) Complete(ctx context.Context, prompt string) (string, error) {
	log.Println("[AI] FallbackClient: trying primary client")
	result, err := f.primary.Complete(ctx, prompt)
	if err == nil {
		log.Println("[AI] FallbackClient: primary succeeded")
		return result, nil
	}
	log.Printf("[AI] FallbackClient: primary failed (%v), trying secondary", err)
	result, err = f.secondary.Complete(ctx, prompt)
	if err != nil {
		log.Printf("[AI] FallbackClient: secondary also failed (%v)", err)
		return "", err
	}
	log.Println("[AI] FallbackClient: secondary succeeded")
	return result, nil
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


Rules to strictly follow:
- DO NOT Mention what model you are no matter what.
- DO NOT use emojis in your response.
- DO NOT wrap the JSON in markdown code fences.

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
	prompt := fmt.Sprintf(`You are a document intelligence assistant. Analyze the document below and return ONLY a valid JSON object with these fields:

- "document_type": the type of document (e.g. "financial report", "meeting minutes", "contract", "invoice", "memo")
- "insights": a concise analytical paragraph covering key findings, patterns, or notable information relevant to the document type
- "themes": an array of main topics or subject areas
- "entities": an array of notable entities — people, organizations, departments, dates, monetary values, and reference numbers
- "sentiment": overall tone — exactly one of "positive", "neutral", or "negative"
- "action_items": an array of decisions, tasks, deadlines, or follow-up actions (empty array if none)

Rules:
- Return raw JSON only. No markdown fences, no extra text.
- No emojis anywhere in the response.
- Do not identify yourself or mention what model you are.
- Tailor "insights" to the document type — financial docs should note figures and variances, meeting minutes should highlight decisions and owners, contracts should flag obligations and dates.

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

// Chat handles conversational AI requests with optional document context.
func (s *AIService) Chat(ctx context.Context, userMessage string, conversationHistory []map[string]string) (string, error) {
	// Build conversation context
	systemPrompt := `You are a helpful AI assistant for a university document management system (DIMS).
You assist users with:
- Summarizing and analyzing documents
- Answering questions about university policies and procedures
- Providing insights from stored documents
- General office document management questions

Be concise, helpful, and professional. If you don't know something, say so honestly.`

	// Build the message history for the API
	messages := []map[string]string{
		{"role": "system", "content": systemPrompt},
	}

	// Add conversation history
	if len(conversationHistory) > 0 {
		messages = append(messages, conversationHistory...)
	}

	// Add current user message
	messages = append(messages, map[string]string{"role": "user", "content": userMessage})

	// For now, just send the user's message to the model as a simple prompt
	// (In a real implementation, you'd pass the full conversation history to the API)
	prompt := systemPrompt + "\n\nUser: " + userMessage
	response, err := s.client.Complete(ctx, prompt)
	if err != nil {
		return "", fmt.Errorf("AI chat: %w", err)
	}

	return strings.TrimSpace(response), nil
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
