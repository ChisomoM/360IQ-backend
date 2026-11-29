package proposals

import (
	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"gorm.io/gorm"
)

// withDocumentAccess narrows a query on proposals to those whose documents the
// actor may open: a proposal about a document, or citing one as evidence, is
// left out unless the actor can open every such document. An actor without a
// loaded user (or of another tenant) can open none, so those proposals are
// hidden. A deleted document cannot be opened either.
func withDocumentAccess(db, q *gorm.DB, actor profiles.Actor) *gorm.DB {
	// The visibility filter gets a session of its own: it runs role lookups on
	// the session it is given, and its OR clauses stay grouped in a subquery.
	visible := func() *gorm.DB {
		base := clean(db)
		allowed := actor.User != nil && actor.User.TenantID == actor.TenantID
		if allowed {
			base = services.ApplyDocumentVisibilityFilter(base, actor.User)
		}
		base = base.Model(&models.Document{}).Where("documents.tenant_id = ?", actor.TenantID)
		if !allowed {
			base = base.Where("1 = 0")
		}
		return base
	}
	return q.
		Where("(proposals.subject_kind IS DISTINCT FROM ? OR proposals.subject_id IS NULL OR proposals.subject_id IN (?))",
			EvidenceDocument, visible().Select("documents.id")).
		Where(`NOT EXISTS (
			SELECT 1 FROM jsonb_array_elements(
				CASE WHEN jsonb_typeof(proposals.evidence) = 'array' THEN proposals.evidence ELSE '[]'::jsonb END) AS ev
			WHERE ev->>'kind' = ?
			  AND NOT COALESCE(ev->>'document_id' IN (?), false))`,
			EvidenceDocument, visible().Select("documents.id::text"))
}

// canOpenDocuments reports whether the actor may open every document the
// proposal is about or cites.
func canOpenDocuments(db *gorm.DB, actor profiles.Actor, p *models.Proposal) (bool, error) {
	var n int64
	q := clean(db).Model(&models.Proposal{}).Where("proposals.tenant_id = ? AND proposals.id = ?", actor.TenantID, p.ID)
	if err := withDocumentAccess(db, q, actor).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}
