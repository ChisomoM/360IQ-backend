package contracts

import (
	"fmt"
	"log"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Reminder windows, in days before the date. A reminder is sent once per window.
var (
	NoticeLeads = []int{60, 30, 7, 0}
	ExpiryLeads = []int{30, 7, 0}
)

// window returns the reminder window a date falls in: the smallest lead that is
// at least daysLeft, or -1 when the date is past or further away than every lead.
func window(daysLeft int, leads []int) int {
	best := -1
	for _, l := range leads {
		if daysLeft >= 0 && daysLeft <= l && (best == -1 || l < best) {
			best = l
		}
	}
	return best
}

func daysBetween(from, to time.Time) int {
	return int(dayOf(to).Sub(dayOf(from)).Hours() / 24)
}

// FormatDate writes a date the way the brand rules ask: 31 Dec 2026.
func FormatDate(t time.Time) string { return t.Format("2 Jan 2006") }

// recipients are the people a contract's alerts go to: whoever added the
// contract and the company's owner, if they still have contracts.view and may
// open the contract's document.
func recipients(db *gorm.DB, c models.Contract, doc *models.Document) []models.User {
	ids := []uuid.UUID{c.CreatedBy}
	var acc models.Account
	if err := clean(db).Where("tenant_id = ? AND id = ?", c.TenantID, c.AccountID).First(&acc).Error; err == nil && acc.OwnerID != nil && *acc.OwnerID != c.CreatedBy {
		ids = append(ids, *acc.OwnerID)
	}
	var out []models.User
	for _, id := range ids {
		var u models.User
		// overrides and extra departments change what a person may see, as in the RBAC middleware
		if err := clean(db).Preload("PermissionOverrides.Permission").Preload("Departments").
			Where("tenant_id = ? AND id = ?", c.TenantID, id).First(&u).Error; err != nil {
			continue
		}
		if !u.IsActive {
			continue
		}
		if !services.UserHasPermission(clean(db), &u, PermView) || !services.CanAccessDocument(clean(db), &u, doc) {
			continue
		}
		out = append(out, u)
	}
	return out
}

// Sweep refreshes key dates that have moved on (a date passed, an automatic
// renewal) and sends the reminders that are due. It is safe to run often: each
// reminder is created once, and its email is sent once.
func (s *Service) Sweep(db *gorm.DB) (created int) {
	today := dayOf(s.Now())
	// least recently refreshed first, so a large backlog rotates instead of starving the rest
	var list []models.Contract
	clean(db).Where("stage IN ? AND (next_key_date < ? OR (renewal_type = 'AUTO' AND end_date < ?))",
		[]string{StageDone, StageFailed}, today, today).Order("updated_at ASC").Limit(500).Find(&list)
	for _, c := range list {
		_ = clean(db).Transaction(func(tx *gorm.DB) error {
			if err := s.recompute(tx, c.TenantID, c.ID); err != nil {
				return err
			}
			return s.syncSignals(tx, c.TenantID, c.ID)
		})
	}

	var due []models.Contract
	clean(db).Where("stage IN ? AND ((notice_deadline BETWEEN ? AND ?) OR (end_date BETWEEN ? AND ?))",
		[]string{StageDone, StageFailed}, today, today.AddDate(0, 0, NoticeLeads[0]), today, today.AddDate(0, 0, ExpiryLeads[0])).
		Limit(2000).Find(&due)
	for _, c := range due {
		created += s.remind(db, c, today)
	}
	s.retryEmails(db, today)
	return created
}

// maxEmailAttempts is how often a reminder email is tried before it is left as failed.
const maxEmailAttempts = 3

// retryEmails sends again the reminder emails that failed, while their date has not passed.
func (s *Service) retryEmails(db *gorm.DB, today time.Time) {
	var failed []models.ContractAlert
	clean(db).Where("emailed_at IS NULL AND email_error <> '' AND email_attempts < ? AND due_date >= ?", maxEmailAttempts, today).
		Limit(200).Find(&failed)
	for _, a := range failed {
		var c models.Contract
		if clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, a.ContractID).First(&c).Error != nil {
			continue
		}
		var u models.User
		if clean(db).Preload("PermissionOverrides.Permission").Preload("Departments").Where("tenant_id = ? AND id = ?", a.TenantID, a.UserID).First(&u).Error != nil || !u.IsActive {
			continue
		}
		doc, err := loadDocument(db, c.TenantID, c.DocumentID)
		if err != nil || !services.UserHasPermission(clean(db), &u, PermView) || !services.CanAccessDocument(clean(db), &u, doc) {
			continue
		}
		var company models.Account
		clean(db).Select("name").Where("tenant_id = ? AND id = ?", c.TenantID, c.AccountID).First(&company)
		s.email(db, a, c, company.Name, u, today)
	}
}

func (s *Service) remind(db *gorm.DB, c models.Contract, today time.Time) int {
	doc, err := loadDocument(db, c.TenantID, c.DocumentID)
	if err != nil {
		return 0
	}
	type item struct {
		kind string
		date time.Time
		lead int
	}
	var items []item
	if c.NoticeDeadline != nil {
		if l := window(daysBetween(today, *c.NoticeDeadline), NoticeLeads); l >= 0 {
			items = append(items, item{"NOTICE", dayOf(*c.NoticeDeadline), l})
		}
	}
	if c.EndDate != nil && c.RenewalType != "AUTO" {
		if l := window(daysBetween(today, *c.EndDate), ExpiryLeads); l >= 0 {
			items = append(items, item{"EXPIRY", dayOf(*c.EndDate), l})
		}
	}
	if len(items) == 0 {
		return 0
	}
	users := recipients(db, c, doc)
	var company models.Account
	clean(db).Where("tenant_id = ? AND id = ?", c.TenantID, c.AccountID).First(&company)
	n := 0
	for _, it := range items {
		for _, u := range users {
			a := models.ContractAlert{
				TenantBaseModel: models.TenantBaseModel{TenantID: c.TenantID},
				ContractID:      c.ID, UserID: u.ID, Kind: it.kind, DueDate: it.date, LeadDays: it.lead, Unconfirmed: !c.DatesConfirmed,
			}
			res := clean(db).Clauses(clause.OnConflict{DoNothing: true}).Create(&a)
			if res.Error != nil || res.RowsAffected == 0 {
				continue // already sent for this window
			}
			n++
			_ = audit(db, profiles.Actor{TenantID: c.TenantID}, "CONTRACT_ALERT", c.ID, map[string]interface{}{"kind": it.kind, "lead_days": it.lead, "user_id": u.ID.String()})
			s.email(db, a, c, company.Name, u, today)
		}
	}
	return n
}

func (s *Service) email(db *gorm.DB, a models.ContractAlert, c models.Contract, company string, u models.User, today time.Time) {
	if s.Mail == nil || strings.TrimSpace(u.Email) == "" {
		return
	}
	days := daysBetween(today, a.DueDate)
	when := fmt.Sprintf("in %d days", days)
	switch days {
	case 0:
		when = "today"
	case 1:
		when = "tomorrow"
	}
	what, subject := "", ""
	if a.Kind == "NOTICE" {
		what = fmt.Sprintf("The notice deadline for %q with %s is %s (%s). Notice to end or change the contract must be given by then.", c.Title, company, FormatDate(a.DueDate), when)
		subject = fmt.Sprintf("ContractIQ: notice deadline %s, %s", FormatDate(a.DueDate), c.Title)
	} else {
		what = fmt.Sprintf("%q with %s ends on %s (%s).", c.Title, company, FormatDate(a.DueDate), when)
		subject = fmt.Sprintf("ContractIQ: contract ends %s, %s", FormatDate(a.DueDate), c.Title)
	}
	body := fmt.Sprintf("Hello %s,\n\n%s\n", strings.TrimSpace(u.FirstName), what)
	if c.EndDate != nil && a.Kind == "NOTICE" {
		body += fmt.Sprintf("The contract ends on %s.\n", FormatDate(*c.EndDate))
	}
	if a.Unconfirmed {
		body += "\nThis date comes from terms that nobody has confirmed yet. Check them in ContractIQ.\n"
	}
	if s.FrontendURL != "" {
		body += fmt.Sprintf("\nOpen the contract: %s/admin/contracts/%s\n", s.FrontendURL, c.ID)
	}
	body += "\n360IQ ContractIQ\n"
	now := s.Now()
	upd := map[string]interface{}{"emailed_at": now, "email_error": "", "email_attempts": gorm.Expr("email_attempts + 1")}
	if err := s.Mail.SendEmail(u.Email, subject, body); err != nil {
		log.Printf("contractiq: alert email failed: %v", err)
		upd = map[string]interface{}{"email_error": "SEND_FAILED", "email_attempts": gorm.Expr("email_attempts + 1")}
	}
	clean(db).Model(&models.ContractAlert{}).Where("id = ?", a.ID).Updates(upd)
}

// AlertView is one reminder in the person's alert list.
type AlertView struct {
	ID            string    `json:"id"`
	ContractID    string    `json:"contract_id"`
	ContractTitle string    `json:"contract_title"`
	CompanyName   string    `json:"company_name"`
	Kind          string    `json:"kind"`
	DueDate       string    `json:"due_date"`
	LeadDays      int       `json:"lead_days"`
	Unconfirmed   bool      `json:"unconfirmed"`
	Read          bool      `json:"read"`
	CreatedAt     time.Time `json:"created_at"`
}

// MyAlerts lists the actor's reminders, unread first, for contracts they may still open.
func (s *Service) MyAlerts(db *gorm.DB, actor profiles.Actor, limit int) ([]AlertView, int, error) {
	var rows []models.ContractAlert
	if err := clean(db).Where("tenant_id = ? AND user_id = ? AND due_date >= ?", actor.TenantID, actor.UserID, dayOf(s.Now()).AddDate(0, 0, -30)).
		Order("read_at IS NOT NULL, due_date ASC").Limit(200).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := []AlertView{}
	unread := 0
	open := map[uuid.UUID]*models.Contract{}
	for _, r := range rows {
		c, seen := open[r.ContractID]
		if !seen {
			c, _, _ = s.Open(db, actor, r.ContractID)
			open[r.ContractID] = c
		}
		if c == nil {
			continue
		}
		if r.ReadAt == nil {
			unread++
		}
		if len(out) >= limit {
			continue
		}
		var company models.Account
		clean(db).Select("name").Where("tenant_id = ? AND id = ?", actor.TenantID, c.AccountID).First(&company)
		out = append(out, AlertView{
			ID: r.ID.String(), ContractID: c.ID.String(), ContractTitle: c.Title, CompanyName: company.Name, Kind: r.Kind,
			DueDate: r.DueDate.Format("2006-01-02"), LeadDays: r.LeadDays, Unconfirmed: r.Unconfirmed, Read: r.ReadAt != nil, CreatedAt: r.CreatedAt,
		})
	}
	return out, unread, nil
}

// MarkAlertRead marks one of the actor's reminders as read.
func (s *Service) MarkAlertRead(db *gorm.DB, actor profiles.Actor, id uuid.UUID) error {
	res := clean(db).Model(&models.ContractAlert{}).Where("tenant_id = ? AND user_id = ? AND id = ? AND read_at IS NULL", actor.TenantID, actor.UserID, id).
		Update("read_at", s.Now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var n int64
		clean(db).Model(&models.ContractAlert{}).Where("tenant_id = ? AND user_id = ? AND id = ?", actor.TenantID, actor.UserID, id).Count(&n)
		if n == 0 {
			return ErrNotFound
		}
	}
	return nil
}
