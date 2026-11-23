package clients

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

// GoogleCalendarClient handles Google Calendar API operations
type GoogleCalendarClient struct {
	oauth2Config *oauth2.Config
	logger       *zap.SugaredLogger
}

// GoogleCalendarEvent represents an event to create in Google Calendar
type GoogleCalendarEvent struct {
	Title          string          // Event title
	Description    string          // Event description
	StartTime      time.Time       // Event start time
	EndTime        time.Time       // Event end time
	Attendees      []string        // Email list of attendees (optional)
	Location       string          // Location (optional)
	ConferenceData *ConferenceData // Google Meet or video call settings
}

// ConferenceData represents video conference settings
type ConferenceData struct {
	ConferenceType string // "hangoutsMeet" for Google Meet
}

// EventResult represents the created event
type EventResult struct {
	EventID       string
	EventURL      string
	HtmlLink      string
	ConferenceURL string // If video conference was added
}

// NewGoogleCalendarClient creates a new Google Calendar client
func NewGoogleCalendarClient(oauth2Config *oauth2.Config, logger *zap.SugaredLogger) *GoogleCalendarClient {
	return &GoogleCalendarClient{
		oauth2Config: oauth2Config,
		logger:       logger,
	}
}

// CreateEventWithToken creates a calendar event using the user's OAuth token
func (c *GoogleCalendarClient) CreateEventWithToken(ctx context.Context, token *oauth2.Token, event *GoogleCalendarEvent) (*EventResult, error) {
	if token == nil {
		return nil, fmt.Errorf("OAuth token is required")
	}

	if token.Expiry.Before(time.Now()) {
		c.logger.Warn("Token expired, would need refresh (not implemented in this MVP)")
	}

	// Create OAuth2 client with the provided token
	httpClient := c.oauth2Config.Client(ctx, token)

	// Create Google Calendar service
	service, err := calendar.NewService(ctx, option.WithHTTPClient(httpClient))
	if err != nil {
		c.logger.Errorw("Failed to create Google Calendar service",
			"error", err.Error(),
		)
		return nil, fmt.Errorf("creating calendar service: %w", err)
	}

	// Build the calendar event
	calendarEvent := &calendar.Event{
		Summary:     event.Title,
		Description: event.Description,
		Start: &calendar.EventDateTime{
			DateTime: event.StartTime.Format(time.RFC3339),
			TimeZone: "UTC",
		},
		End: &calendar.EventDateTime{
			DateTime: event.EndTime.Format(time.RFC3339),
			TimeZone: "UTC",
		},
	}

	// Add location if provided
	if event.Location != "" {
		calendarEvent.Location = event.Location
	}

	// Add attendees if provided
	if len(event.Attendees) > 0 {
		for _, email := range event.Attendees {
			calendarEvent.Attendees = append(calendarEvent.Attendees, &calendar.EventAttendee{
				Email: email,
			})
		}
	}

	// Add Google Meet if requested
	if event.ConferenceData != nil && event.ConferenceData.ConferenceType == "hangoutsMeet" {
		calendarEvent.ConferenceData = &calendar.ConferenceData{
			CreateRequest: &calendar.CreateConferenceRequest{
				RequestId: generateRequestID(),
				ConferenceSolutionKey: &calendar.ConferenceSolutionKey{
					Type: "hangoutsMeet",
				},
			},
		}
	}

	c.logger.Infow("Creating calendar event",
		"title", event.Title,
		"start", event.StartTime,
		"end", event.EndTime,
		"attendeeCount", len(event.Attendees),
	)

	// Insert the event
	createdEvent, err := service.Events.Insert("primary", calendarEvent).
		ConferenceDataVersion(1).
		Do()
	if err != nil {
		c.logger.Errorw("Failed to create calendar event",
			"error", err.Error(),
			"title", event.Title,
		)
		return nil, fmt.Errorf("creating calendar event: %w", err)
	}

	c.logger.Infow("Calendar event created successfully",
		"eventID", createdEvent.Id,
		"eventLink", createdEvent.HtmlLink,
	)

	// Extract conference URL if present
	conferenceURL := ""
	if createdEvent.ConferenceData != nil && createdEvent.ConferenceData.EntryPoints != nil {
		for _, ep := range createdEvent.ConferenceData.EntryPoints {
			if ep.EntryPointType == "video" {
				conferenceURL = ep.Uri
				break
			}
		}
	}

	return &EventResult{
		EventID:       createdEvent.Id,
		EventURL:      createdEvent.HtmlLink,
		HtmlLink:      createdEvent.HtmlLink,
		ConferenceURL: conferenceURL,
	}, nil
}

// generateRequestID creates a unique request ID for conference creation
func generateRequestID() string {
	return fmt.Sprintf("360iq-event-%d", time.Now().UnixNano())
}
