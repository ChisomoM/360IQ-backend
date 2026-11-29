package services

import (
	"backend/external/clients"
	"backend/models"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// ChatService handles document search and AI interactions for chat interface
type ChatService struct {
	documentService      *DocumentService
	aiService            *AIService
	extractionService    *ExtractionService
	googleOAuthService   *GoogleOAuthService
	googleCalendarClient *clients.GoogleCalendarClient
	logger               *zap.SugaredLogger
}

// NewChatService creates a new chat service
func NewChatService(
	documentService *DocumentService,
	aiService *AIService,
	extractionService *ExtractionService,
	googleOAuthService *GoogleOAuthService,
	googleCalendarClient *clients.GoogleCalendarClient,
	logger *zap.SugaredLogger,
) *ChatService {
	return &ChatService{
		documentService:      documentService,
		aiService:            aiService,
		extractionService:    extractionService,
		googleOAuthService:   googleOAuthService,
		googleCalendarClient: googleCalendarClient,
		logger:               logger,
	}
}

// ErrChatDocumentNotFound is returned for a missing document and for one the
// actor may not access, so callers cannot tell the two apart.
var ErrChatDocumentNotFound = errors.New("document not found")

// SearchResult represents a single search result
type SearchResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Preview   string `json:"preview"`
	Owner     string `json:"owner,omitempty"`
	Status    string `json:"status,omitempty"`
	Category  string `json:"category,omitempty"`
}

// SearchResponse contains search results
type SearchResponse struct {
	Results []SearchResult `json:"results"`
	Total   int64          `json:"total"`
	Query   string         `json:"query"`
}

// DocumentDetails contains full details of a document for chat display
type DocumentDetails struct {
	ID        string       `json:"id"`
	Title     string       `json:"title"`
	Type      string       `json:"type"`
	CreatedAt string       `json:"created_at"`
	Owner     string       `json:"owner,omitempty"`
	Status    string       `json:"status,omitempty"`
	Category  string       `json:"category,omitempty"`
	Summary   string       `json:"summary,omitempty"`
	KeyPoints []string     `json:"key_points,omitempty"`
	Entities  EntityResult `json:"entities"`
}

// EntityResult contains extracted entities from a document
type EntityResult struct {
	People        []string `json:"people,omitempty"`
	Dates         []string `json:"dates,omitempty"`
	Amounts       []string `json:"amounts,omitempty"`
	Organizations []string `json:"organizations,omitempty"`
	Themes        []string `json:"themes,omitempty"`
}

// SearchDocuments performs full-text search on documents
// Uses title, description, and category fields
// Only documents the actor may open are returned (ApplyDocumentVisibilityFilter).
func (s *ChatService) SearchDocuments(db *gorm.DB, actor *models.User, query string, limit int) (*SearchResponse, error) {
	if actor == nil {
		return nil, fmt.Errorf("acting user is required")
	}
	if query == "" {
		return nil, fmt.Errorf("search query cannot be empty")
	}

	if limit == 0 {
		limit = 5 // Default limit
	}
	if limit > 50 {
		limit = 50 // Max limit
	}

	s.logger.Infow("Searching documents",
		"query", query,
		"limit", limit,
	)

	var documents []models.Document
	var total int64

	// Search using title and description (simple LIKE search for MVP)
	// For production, consider PostgreSQL full-text search or vector embeddings
	searchPattern := "%" + query + "%"

	// The visibility filter is applied to its own session so its OR clauses are
	// grouped and cannot widen the search condition below.
	visible := ApplyDocumentVisibilityFilter(db.Session(&gorm.Session{}), actor)
	result := visible.Where("(title ILIKE ? OR description ILIKE ? OR category ILIKE ?)", searchPattern, searchPattern, searchPattern).
		Preload("Owner").
		Preload("Owner.Department").
		Limit(limit).
		Find(&documents)

	if result.Error != nil && result.Error != gorm.ErrRecordNotFound {
		s.logger.Errorw("Search error",
			"error", result.Error.Error(),
			"query", query,
		)
		return nil, fmt.Errorf("search failed: %w", result.Error)
	}

	total = result.RowsAffected

	// Convert to search results
	results := make([]SearchResult, len(documents))
	for i, doc := range documents {
		ownerName := ""
		if doc.OwnerID != uuid.Nil && doc.Owner != nil {
			ownerName = fmt.Sprintf("%s %s", doc.Owner.FirstName, doc.Owner.LastName)
		}

		results[i] = SearchResult{
			ID:        doc.ID.String(),
			Title:     doc.Title,
			Type:      doc.DocumentType,
			CreatedAt: doc.CreatedAt.Format("2006-01-02"),
			Preview:   truncateString(doc.Description, 100),
			Owner:     ownerName,
			Status:    doc.Status,
			Category:  doc.Category,
		}
	}

	s.logger.Infow("Search completed",
		"query", query,
		"results", len(results),
	)

	return &SearchResponse{
		Results: results,
		Total:   total,
		Query:   query,
	}, nil
}

// GetDocumentContext retrieves full document context including summary and entities
// An unknown document and one the actor may not open give the same error, so
// existence is not revealed. Access is checked before any text extraction or AI call.
func (s *ChatService) GetDocumentContext(db *gorm.DB, actor *models.User, documentID string, tenantID string) (*DocumentDetails, error) {
	s.logger.Infow("Getting document context",
		"documentID", documentID,
	)

	if actor == nil {
		return nil, ErrChatDocumentNotFound
	}

	// Parse and fetch document
	doc, err := s.documentService.GetDocument(db, parseStringToUUID(documentID), nil)
	if err != nil {
		s.logger.Errorw("Document not found",
			"error", err.Error(),
			"documentID", documentID,
		)
		return nil, ErrChatDocumentNotFound
	}

	if !CanAccessDocument(db, actor, doc) {
		s.logger.Warnw("Document context denied",
			"documentID", documentID,
			"userID", actor.ID.String(),
		)
		return nil, ErrChatDocumentNotFound
	}

	ownerName := ""
	if doc.OwnerID != uuid.Nil {
		var owner models.User
		if err := db.First(&owner, "id = ?", doc.OwnerID).Error; err == nil {
			ownerName = fmt.Sprintf("%s %s", owner.FirstName, owner.LastName)
		}
	}

	// Extract text from document
	text, err := s.extractionService.ExtractText(tenantID, doc.FilePath)
	if err != nil {
		s.logger.Warnw("Failed to extract text",
			"error", err.Error(),
			"filePath", doc.FilePath,
		)
		// Continue without extraction
		text = ""
	}

	details := &DocumentDetails{
		ID:        doc.ID.String(),
		Title:     doc.Title,
		Type:      doc.DocumentType,
		CreatedAt: doc.CreatedAt.Format("2006-01-02"),
		Owner:     ownerName,
		Status:    doc.Status,
		Category:  doc.Category,
	}

	// Generate summary and extract entities if we have text
	if text != "" && len(text) > 50 {
		// Call AI service to get summary and analysis
		aiCtx := db.Statement.Context
		if aiCtx == nil {
			aiCtx = context.Background()
		}
		aiActor := AIActor{TenantID: tenantID, UserID: &actor.ID}
		summary, err := s.aiService.Summarize(aiCtx, aiActor, text, doc.Title, doc.DocumentType)
		if err == nil && summary != nil {
			details.Summary = summary.Summary
			details.KeyPoints = summary.KeyPoints
		}

		// Get entities from analysis
		analysis, err := s.aiService.Analyze(aiCtx, aiActor, text, doc.Title, doc.DocumentType)
		if err == nil && analysis != nil {
			details.Entities = EntityResult{
				People:        analysis.Entities,
				Dates:         extractDates(text),   // Simple extraction
				Amounts:       extractAmounts(text), // Simple extraction
				Themes:        analysis.Themes,
				Organizations: analysis.Entities, // Placeholder
			}
		}
	}

	s.logger.Infow("Document context retrieved",
		"documentID", documentID,
	)

	return details, nil
}

// Helper functions

func truncateString(s string, length int) string {
	if len(s) <= length {
		return s
	}
	return s[:length] + "..."
}

func parseStringToUUID(s string) uuid.UUID {
	// Parse string to UUID, return zero UUID on error
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func extractDates(text string) []string {
	// Simple date extraction - in production, use proper date parsing
	// This is a placeholder that would be replaced with proper logic
	return []string{}
}

func extractAmounts(text string) []string {
	// Simple amount extraction - in production, use regex patterns
	// This is a placeholder that would be replaced with proper logic
	return []string{}
}

// AddToCalendarEvent represents a request to add document to calendar
type AddToCalendarRequest struct {
	DocumentID       string    `json:"document_id"`
	SuggestedDate    time.Time `json:"suggested_date,omitempty"`
	SuggestedTime    string    `json:"suggested_time,omitempty"`     // Format: "14:30"
	Duration         int       `json:"duration,omitempty"`           // Minutes, default 60
	AddMeet          bool      `json:"add_meet,omitempty"`           // Add Google Meet link
	AttendeesFromDoc []string  `json:"attendees_from_doc,omitempty"` // People mentioned in document
}

// AddToCalendarResponse represents the calendar event creation result
type AddToCalendarResponse struct {
	Success       bool   `json:"success"`
	EventID       string `json:"event_id,omitempty"`
	EventURL      string `json:"event_url,omitempty"`
	ConferenceURL string `json:"conference_url,omitempty"`
	Message       string `json:"message"`
}

// AddDocumentToCalendar creates a calendar event for a document
func (s *ChatService) AddDocumentToCalendar(
	db *gorm.DB,
	ctx context.Context,
	userID string,
	tenantID string,
	req *AddToCalendarRequest,
) (*AddToCalendarResponse, error) {
	s.logger.Infow("Adding document to calendar",
		"documentID", req.DocumentID,
		"userID", userID,
	)

	// Get user's calendar token
	calendarToken, err := s.googleOAuthService.GetToken(db, parseStringToUUID(userID), tenantID)
	if err != nil {
		s.logger.Errorw("User has no calendar token",
			"error", err.Error(),
			"userID", userID,
		)
		return &AddToCalendarResponse{
			Success: false,
			Message: "Google Calendar not connected. Please connect your calendar first.",
		}, nil
	}

	// Fetch document details
	doc, err := s.documentService.GetDocument(db, parseStringToUUID(req.DocumentID), nil)
	if err != nil {
		s.logger.Errorw("Document not found",
			"error", err.Error(),
			"documentID", req.DocumentID,
		)
		return &AddToCalendarResponse{
			Success: false,
			Message: "Document not found",
		}, nil
	}

	// The event copies the document title, type and category, so the user must be
	// able to open the document. Same answer as a missing document.
	var actor models.User
	if err := db.First(&actor, "id = ?", userID).Error; err != nil || !CanAccessDocument(db, &actor, doc) {
		return &AddToCalendarResponse{
			Success: false,
			Message: "Document not found",
		}, nil
	}

	// Determine event time
	startTime := time.Now().AddDate(0, 0, 1) // Tomorrow by default
	if !req.SuggestedDate.IsZero() {
		startTime = req.SuggestedDate
	}

	// Parse suggested time if provided
	if req.SuggestedTime != "" {
		// Parse "14:30" format
		t, err := time.Parse("15:04", req.SuggestedTime)
		if err == nil {
			startTime = startTime.Add(time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute)
		}
	}

	// Default duration
	duration := 60
	if req.Duration > 0 {
		duration = req.Duration
	}
	endTime := startTime.Add(time.Duration(duration) * time.Minute)

	// Build document summary
	summary := fmt.Sprintf("Review - %s", doc.Title)
	description := fmt.Sprintf("Document Review\n\nTitle: %s\nType: %s\nCategory: %s\n\nDocument summary and details available in 360IQ.",
		doc.Title, doc.DocumentType, doc.Category)

	// Build attendee list
	attendees := req.AttendeesFromDoc
	if calendarToken.Email != "" && !contains(attendees, calendarToken.Email) {
		attendees = append(attendees, calendarToken.Email)
	}

	// Create calendar event object
	calendarEvent := &clients.GoogleCalendarEvent{
		Title:       summary,
		Description: description,
		StartTime:   startTime,
		EndTime:     endTime,
		Attendees:   attendees,
		Location:    "360IQ",
	}

	// Add Google Meet if requested
	if req.AddMeet {
		calendarEvent.ConferenceData = &clients.ConferenceData{
			ConferenceType: "hangoutsMeet",
		}
	}

	// Convert token to oauth2.Token
	oauth2Token := s.googleOAuthService.ConvertToOAuth2Token(calendarToken)

	// Create the event
	eventResult, err := s.googleCalendarClient.CreateEventWithToken(ctx, oauth2Token, calendarEvent)
	if err != nil {
		s.logger.Errorw("Failed to create calendar event",
			"error", err.Error(),
			"documentID", req.DocumentID,
		)
		return &AddToCalendarResponse{
			Success: false,
			Message: fmt.Sprintf("Failed to create calendar event: %v", err),
		}, nil
	}

	// Update token last used
	_ = s.googleOAuthService.UpdateTokenLastUsed(db, calendarToken.ID.String())

	s.logger.Infow("Calendar event created successfully",
		"eventID", eventResult.EventID,
		"documentID", req.DocumentID,
	)

	return &AddToCalendarResponse{
		Success:       true,
		EventID:       eventResult.EventID,
		EventURL:      eventResult.HtmlLink,
		ConferenceURL: eventResult.ConferenceURL,
		Message:       fmt.Sprintf("✓ Added to your calendar: %s", summary),
	}, nil
}

// contains checks if a string is in a slice
func contains(slice []string, item string) bool {
	for _, v := range slice {
		if v == item {
			return true
		}
	}
	return false
}
