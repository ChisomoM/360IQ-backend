// Package deals implements the deal record: one opportunity with one company,
// its configurable stages and gates, buying committee, stage history, currency
// and the signals a won deal feeds to ValueIQ. The contract is docs/DEALS_API.md.
//
// Everything is tenant scoped and filtered by Actor.TenantID explicitly, like
// ProfileIQ, so the functions work with the request's tenant session and with
// a plain connection alike.
package deals

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Permission codes.
const (
	PermView     = "deals.view"
	PermManage   = "deals.manage"
	PermValue    = "deals.view_value"
	PermViewAll  = "deals.view_all"
	PermOverride = "deals.override_gate"
	PermConfig   = "deals.configure"
)

// Errors the handler maps to HTTP answers.
var (
	ErrNotFound  = errors.New("not found")
	ErrInvalid   = errors.New("invalid")
	ErrConflict  = errors.New("conflict")
	ErrForbidden = errors.New("forbidden")
)

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func conflict(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

func forbidden(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrForbidden, fmt.Sprintf(format, args...))
}

// UserMessage is the text after the error kind, for showing to the user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, p := range []error{ErrInvalid, ErrConflict, ErrForbidden, ErrNotFound} {
		if i := strings.Index(msg, p.Error()+": "); i >= 0 {
			return msg[i+len(p.Error())+2:]
		}
	}
	return msg
}

// GateError is a move or edit the stage gate refuses. Missing lists the gate
// fields that are not filled, in the order of the gate field list.
type GateError struct {
	StageID     uuid.UUID
	StageName   string
	Missing     []string
	CanOverride bool
	// Locked is true when a field that can never be overridden is missing
	Locked bool
}

func (e *GateError) Error() string {
	labels := make([]string, 0, len(e.Missing))
	for _, f := range e.Missing {
		labels = append(labels, GateFieldLabel(f))
	}
	return e.StageName + " needs: " + strings.Join(labels, ", ") + "."
}

// Actor is the user acting on deals, with what their permissions allow.
type Actor struct {
	profiles.Actor
	Manage    bool
	ViewValue bool
	Override  bool
	Configure bool
	// AllDeals is true when the actor sees every deal; otherwise Departments
	// lists the departments whose deals they see, besides their own deals.
	AllDeals    bool
	Departments []uuid.UUID
}

// ActorFor works out what a user may do with deals. Other modules call it to
// build an Actor from their profiles.Actor; actor.User must be set.
func ActorFor(db *gorm.DB, pa profiles.Actor) Actor {
	a := Actor{Actor: pa}
	if pa.User == nil {
		return a
	}
	q := clean(db)
	has := func(code string) bool { return services.UserHasPermission(q, pa.User, code) }
	a.Manage = has(PermManage)
	a.ViewValue = has(PermValue)
	a.Override = has(PermOverride)
	a.Configure = has(PermConfig)
	ids, global := services.GetEffectiveDepartmentIDs(q, pa.User)
	a.AllDeals = global || has(PermViewAll)
	a.Departments = ids
	return a
}

// SystemActor acts for seeding and migrations: it sees and may do everything.
func SystemActor(tenantID string) Actor {
	return Actor{Actor: profiles.Actor{TenantID: tenantID, CanSeeSensitive: true}, Manage: true, ViewValue: true, Override: true, Configure: true, AllDeals: true}
}

func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// scoped narrows a query on deals (aliased d, or the plain table when alias is
// "") to the deals the actor may see: their own, their departments' or all.
func (a Actor) scoped(q *gorm.DB, alias string) *gorm.DB {
	col := func(c string) string {
		if alias == "" {
			return c
		}
		return alias + "." + c
	}
	q = q.Where(col("tenant_id")+" = ?", a.TenantID)
	if a.AllDeals {
		return q
	}
	if len(a.Departments) == 0 {
		return q.Where(col("owner_id")+" = ?", a.UserID)
	}
	return q.Where("("+col("owner_id")+" = ? OR "+col("department_id")+" IN ?)", a.UserID, a.Departments)
}

// canSee reports whether the actor may see this deal.
func (a Actor) canSee(d *models.Deal) bool {
	if d.TenantID != a.TenantID {
		return false
	}
	if a.AllDeals || d.OwnerID == a.UserID {
		return true
	}
	if d.DepartmentID != nil {
		for _, id := range a.Departments {
			if id == *d.DepartmentID {
				return true
			}
		}
	}
	return false
}

// VisibleDealIDs is a subquery of the ids of deals the actor may see, for other
// modules (the company timeline, signals) that hide entries of other deals.
func VisibleDealIDs(db *gorm.DB, a Actor) *gorm.DB {
	return a.scoped(clean(db).Model(&models.Deal{}).Select("id"), "")
}

// audit writes an audit row with ids and field names, never values.
func audit(tx *gorm.DB, a Actor, action string, id uuid.UUID, details map[string]interface{}) error {
	if a.UserID == uuid.Nil {
		return nil // system actions (seed, migrations) are not user actions
	}
	b, _ := json.Marshal(details)
	return clean(tx).Create(&models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: a.TenantID},
		UserID:          a.UserID, Action: action, Resource: "deals", ResourceID: id.String(), Details: string(b),
	}).Error
}

// lusaka is the business time zone: days are counted in Zambia, not in UTC.
var lusaka = func() *time.Location {
	if l, err := time.LoadLocation("Africa/Lusaka"); err == nil {
		return l
	}
	return time.FixedZone("CAT", 2*60*60)
}()

// dayOf is the calendar day of t in Lusaka, as midnight UTC.
func dayOf(t time.Time) time.Time {
	l := t.In(lusaka)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// daysBetween counts whole calendar days (Lusaka) from a to b.
func daysBetween(a, b time.Time) int {
	n := int(dayOf(b).Sub(dayOf(a)).Hours() / 24)
	if n < 0 {
		return 0
	}
	return n
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	return strings.Contains(m, "23505") || strings.Contains(m, "duplicate key")
}
