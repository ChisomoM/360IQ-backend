package docknow

import (
	"context"
	"errors"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// PageCounts says how the pages of a document's current version were read.
type PageCounts struct {
	Total   int `json:"total"`
	Typed   int `json:"typed"`   // read directly from the file
	Scanned int `json:"scanned"` // scanned pages and images, read or not
	Pending int `json:"pending"` // scanned and not yet read by the model
}

const (
	backgroundWorkers = 2
	backgroundTimeout = 5 * time.Minute
)

// backgroundSlots bounds how many uploads are extracted at once.
var backgroundSlots = make(chan struct{}, backgroundWorkers)

// ExtractTyped saves the text that can be read without the model, for the
// document's current version. Scanned pages and images are saved as pending and
// read on first use. It is a system call for use after an upload: only the
// tenant is checked and nothing is returned.
func (s *Service) ExtractTyped(ctx context.Context, db *gorm.DB, tenantID string, documentID uuid.UUID) error {
	doc, err := loadDocument(db, tenantID, documentID)
	if err != nil {
		return err
	}
	return s.ensure(ctx, db, doc, uuid.Nil, false)
}

// ExtractInBackground runs ExtractTyped after an upload without holding up the
// request, and logs the page counts. A failure is only logged: the first read
// extracts the document again.
func (s *Service) ExtractInBackground(db *gorm.DB, tenantID string, documentID uuid.UUID, log *zap.SugaredLogger) {
	go func() {
		backgroundSlots <- struct{}{}
		defer func() { <-backgroundSlots }()
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("docknow: extracting document %s panicked: %v", documentID, r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), backgroundTimeout)
		defer cancel()
		session := db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
		err := s.ExtractTyped(ctx, session, tenantID, documentID)
		if errors.Is(err, ErrUnsupported) {
			return
		}
		if err != nil {
			log.Warnf("docknow: extracting document %s: %v", documentID, err)
			return
		}
		c, err := s.counts(session, tenantID, documentID)
		if err != nil {
			log.Warnf("docknow: counting pages of document %s: %v", documentID, err)
			return
		}
		log.Infof("docknow: document %s: %d pages, %d typed, %d scanned (%d not yet read)",
			documentID, c.Total, c.Typed, c.Scanned, c.Pending)
	}()
}

// Counts reports the typed and scanned pages of a document the actor may open.
// All values are zero when nothing has been extracted yet.
func (s *Service) Counts(ctx context.Context, db *gorm.DB, actor profiles.Actor, documentID uuid.UUID) (PageCounts, error) {
	if _, err := visibleDocument(db, actor, documentID); err != nil {
		return PageCounts{}, err
	}
	return s.counts(db.WithContext(ctx), actor.TenantID, documentID)
}

func (s *Service) counts(db *gorm.DB, tenantID string, documentID uuid.UUID) (PageCounts, error) {
	var c PageCounts
	doc, err := loadDocument(db, tenantID, documentID)
	if err != nil {
		return c, err
	}
	var rows []struct {
		Method string
		N      int
	}
	if err := clean(db).Model(&models.DocumentPage{}).Select("method, count(*) AS n").
		Where("tenant_id = ? AND document_id = ? AND version = ?", tenantID, documentID, doc.Version).
		Group("method").Scan(&rows).Error; err != nil {
		return c, err
	}
	for _, r := range rows {
		c.Total += r.N
		switch r.Method {
		case MethodPending:
			c.Pending += r.N
			c.Scanned += r.N
		case MethodNative:
			c.Scanned += r.N
		default:
			c.Typed += r.N
		}
	}
	return c, nil
}
