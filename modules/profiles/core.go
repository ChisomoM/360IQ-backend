// Package profiles implements ProfileIQ: person and company profiles built on
// the existing Contact (person) and Account (company) models.
//
// Everything here is tenant scoped. Functions take a *gorm.DB plus an Actor and
// always filter by Actor.TenantID explicitly, so they work with the request's
// tenant-scoped session and with a plain connection alike.
package profiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Entity types.
const (
	EntityPerson  = "PERSON"
	EntityCompany = "COMPANY"
)

// Errors returned by the service. Handlers map them to HTTP statuses.
var (
	ErrNotFound   = errors.New("record not found")
	ErrInvalid    = errors.New("invalid request")
	ErrConflict   = errors.New("conflict")
	ErrUnsafeUndo = errors.New("undo is not safe")
)

// invalid builds an ErrInvalid with a user-facing message.
func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// UserMessage strips the sentinel prefix so an error can be shown to a user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, s := range []error{ErrInvalid, ErrConflict, ErrUnsafeUndo, ErrNotFound} {
		msg = strings.TrimPrefix(msg, s.Error()+": ")
	}
	return msg
}

// Actor is the user performing an operation.
type Actor struct {
	UserID          uuid.UUID
	TenantID        string
	CanSeeSensitive bool         // profiles.view_sensitive
	User            *models.User // optional; required for document access checks
}

// Masked reports whether sensitive values must be hidden from this actor.
func (a Actor) Masked() bool { return !a.CanSeeSensitive }

// clean returns a session without clauses carried over from a tenant-scoped
// request session, so queries below can join tables without ambiguous columns.
func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// inTx runs fn in a transaction. When lockKind is non-empty it first takes a
// tenant-scoped advisory lock so concurrent creates and merges serialise.
func inTx(db *gorm.DB, tenantID, lockKind string, fn func(tx *gorm.DB) error) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		if lockKind != "" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?), hashtext(?))", tenantID, "profileiq:"+lockKind).Error; err != nil {
				return err
			}
		}
		return fn(tx)
	})
}

func lockForUpdate(tx *gorm.DB) *gorm.DB {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

func parseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return uuid.Nil, invalid("invalid id")
	}
	return id, nil
}

// loadContact fetches a live (not deleted, not merged) person in the tenant.
func loadContact(tx *gorm.DB, tenantID string, id uuid.UUID, lock bool) (*models.Contact, error) {
	q := clean(tx)
	if lock {
		q = lockForUpdate(q)
	}
	var c models.Contact
	err := q.Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, id).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: person not found", ErrNotFound)
	}
	return &c, err
}

// loadAccount fetches a live company in the tenant.
func loadAccount(tx *gorm.DB, tenantID string, id uuid.UUID, lock bool) (*models.Account, error) {
	q := clean(tx)
	if lock {
		q = lockForUpdate(q)
	}
	var a models.Account
	err := q.Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, id).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: company not found", ErrNotFound)
	}
	return &a, err
}

func dateOnly(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return &d
}

func today() time.Time {
	n := time.Now().UTC()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func jsonList(s string) []string {
	out := []string{}
	if strings.TrimSpace(s) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func toJSONList(items []string) string {
	clean := []string{}
	seen := map[string]bool{}
	for _, it := range items {
		it = strings.TrimSpace(it)
		k := strings.ToLower(it)
		if it == "" || seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, it)
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

func fullName(first, last string) string {
	return strings.TrimSpace(strings.TrimSpace(first) + " " + strings.TrimSpace(last))
}

// audit writes an audit log row. Details never contain field values, only
// names of fields and identifiers, because the audit log can be read by
// roles that may not see sensitive profile data.
func audit(tx *gorm.DB, actor Actor, action, resource string, resourceID uuid.UUID, details map[string]interface{}) error {
	if actor.UserID == uuid.Nil {
		return nil // system actors (seed, migrations) are not user actions
	}
	b, _ := json.Marshal(details)
	row := models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		UserID:          actor.UserID,
		Action:          action,
		Resource:        resource,
		ResourceID:      resourceID.String(),
		Details:         string(b),
	}
	return clean(tx).Create(&row).Error
}

// recompute fills the normalised columns of a person.
func recomputeContact(c *models.Contact) {
	c.NormalizedEmail = NormalizeEmail(c.Email)
	c.NormalizedPhone = NormalizePhone(firstNonEmpty(c.Phone, c.Mobile))
	c.NormalizedName = NormalizePersonName(c.FirstName, c.LastName)
}

// recomputeAccount fills the normalised columns of a company.
func recomputeAccount(a *models.Account) {
	a.NormalizedName = NormalizeCompanyName(a.Name)
	a.NormalizedPhone = NormalizePhone(a.Phone)
	d := CompanyDomain(a.Domain)
	if d == "" {
		d = CompanyDomain(a.Website)
	}
	a.Domain = d
}

// RecomputeContact and RecomputeAccount are exported for modules (such as the
// legacy accounts service) that write to the models directly.
func RecomputeContact(c *models.Contact) { recomputeContact(c) }
func RecomputeAccount(a *models.Account) { recomputeAccount(a) }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
