package profiles

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Outcomes of CreatePerson / CreateCompany.
const (
	OutcomeCreated  = "CREATED"
	OutcomeLinked   = "LINKED_EXISTING"
	OutcomePossible = "POSSIBLE_DUPLICATES"
)

// PersonInput is the data for a new person. Empty strings mean "not provided".
type PersonInput struct {
	FirstName        string
	LastName         string
	Title            string
	Department       string
	Seniority        string
	BuyingRole       string
	Email            string
	Phone            string
	Mobile           string
	LinkedInURL      string
	PreferredChannel string
	ConsentStatus    string
	StatedNeeds      string
	Commitments      string
	Notes            string
	Interests        []string

	CompanyID *uuid.UUID // link the person to this company
	StartDate *time.Time // when they started at CompanyID, if known
}

func (in PersonInput) fields() []FieldInput {
	vals := []FieldInput{
		{"first_name", in.FirstName}, {"last_name", in.LastName}, {"title", in.Title},
		{"department", in.Department}, {"seniority", in.Seniority}, {"buying_role", in.BuyingRole},
		{"email", in.Email}, {"phone", in.Phone}, {"mobile", in.Mobile}, {"linkedin_url", in.LinkedInURL},
		{"preferred_channel", in.PreferredChannel}, {"consent_status", in.ConsentStatus},
		{"stated_needs", in.StatedNeeds}, {"commitments", in.Commitments}, {"notes", in.Notes},
	}
	if len(in.Interests) > 0 {
		vals = append(vals, FieldInput{"interests", toJSONList(in.Interests)})
	}
	out := make([]FieldInput, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v.Value) != "" {
			out = append(out, v)
		}
	}
	return out
}

// CreateOptions control CreatePerson and CreateCompany.
type CreateOptions struct {
	// ConfirmCreate creates the record even when possible duplicates exist.
	ConfirmCreate bool
	Source        SourceInput
}

// CreateResult is the outcome of a create call.
type CreateResult struct {
	Outcome string       `json:"outcome"`
	ID      uuid.UUID    `json:"id"` // created or matched record; uuid.Nil for POSSIBLE_DUPLICATES
	Match   *MatchResult `json:"match"`
}

// CreatePerson checks for duplicates then creates the person, all under a
// tenant-scoped advisory lock so two concurrent calls cannot both create it.
//
//	strong match   -> the incoming values fill empty fields of the existing person
//	                  (differing values are kept as alternatives) and the company link is ensured
//	possible match -> nothing is written unless opts.ConfirmCreate
//	otherwise      -> a new person is created
func CreatePerson(db *gorm.DB, actor Actor, in PersonInput, opts CreateOptions) (*CreateResult, error) {
	if strings.TrimSpace(in.FirstName) == "" && strings.TrimSpace(in.LastName) == "" {
		return nil, invalid("first name or last name is required")
	}
	var result *CreateResult
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		if in.CompanyID != nil {
			if _, err := loadAccountShared(tx, actor.TenantID, *in.CompanyID); err != nil {
				return err
			}
		}
		match, err := MatchPerson(tx, actor.TenantID, PersonMatchInput{
			FirstName: in.FirstName, LastName: in.LastName, Email: in.Email, Phone: firstNonEmpty(in.Phone, in.Mobile), CompanyID: in.CompanyID, Masked: actor.Masked(),
		})
		if err != nil {
			return err
		}
		if match.Level == MatchStrong && !opts.ConfirmCreate {
			target := match.Candidates[0].ID
			src := opts.Source
			src.FillOnly = true
			// names are how we matched; only fill the rest
			vals := []FieldInput{}
			for _, f := range in.fields() {
				if f.Field != "first_name" && f.Field != "last_name" {
					vals = append(vals, f)
				}
			}
			if _, err := SaveFieldValues(tx, actor, EntityPerson, target, vals, src); err != nil {
				return err
			}
			if in.CompanyID != nil {
				if err := ensureActiveLink(tx, actor, target, *in.CompanyID, in.Title, in.StartDate); err != nil {
					return err
				}
			}
			if err := audit(tx, actor, "PROFILE_PERSON_MATCHED", "profiles", target, map[string]interface{}{"reasons": match.Candidates[0].Reasons}); err != nil {
				return err
			}
			result = &CreateResult{Outcome: OutcomeLinked, ID: target, Match: match}
			return nil
		}
		if match.Level == MatchPossible && !opts.ConfirmCreate {
			result = &CreateResult{Outcome: OutcomePossible, Match: match}
			return nil
		}

		c := models.Contact{TenantID: actor.TenantID, Status: "ACTIVE", Seniority: "STAFF", BuyingRole: "USER", ConsentStatus: "UNKNOWN", Interests: "[]"}
		if err := clean(tx).Create(&c).Error; err != nil {
			return err
		}
		fields := in.fields()
		if _, err := SaveFieldValues(tx, actor, EntityPerson, c.ID, fields, opts.Source); err != nil {
			return err
		}
		if in.CompanyID != nil {
			if _, err := addLinkTx(tx, actor, LinkInput{ContactID: c.ID, AccountID: *in.CompanyID, Title: in.Title, Department: in.Department, StartDate: in.StartDate, IsPrimary: true}); err != nil {
				return err
			}
		}
		src, _ := opts.Source.normalised()
		if _, err := addInteractionTx(tx, actor, InteractionInput{
			ContactID: &c.ID, AccountID: in.CompanyID, Kind: "SYSTEM", Summary: "Profile created", SourceType: src.Type, SourceRef: src.Ref,
		}); err != nil {
			return err
		}
		names := make([]string, len(fields))
		for i, f := range fields {
			names[i] = f.Field
		}
		if err := audit(tx, actor, "PROFILE_PERSON_CREATE", "profiles", c.ID, map[string]interface{}{"fields": names, "confirmed_over_duplicates": match.Level == MatchPossible}); err != nil {
			return err
		}
		if err := queueDetailDuplicates(tx, actor, EntityPerson, c.ID, PersonMatchInput{
			FirstName: in.FirstName, LastName: in.LastName, Email: in.Email, Phone: firstNonEmpty(in.Phone, in.Mobile), CompanyID: in.CompanyID,
		}, CompanyMatchInput{}); err != nil {
			return err
		}
		result = &CreateResult{Outcome: OutcomeCreated, ID: c.ID, Match: match}
		return nil
	})
	return result, err
}

// UpdatePersonInput lists the fields to change; absent keys are left alone.
// Values containing the mask placeholder are ignored, so masked values shown
// to a viewer can never be written back.
type UpdatePersonInput struct {
	Fields    map[string]string
	Interests *[]string
	Source    SourceInput
	// ConfirmDuplicate saves an email or phone that another person already has.
	ConfirmDuplicate bool
}

// UpdatePerson applies confirmed edits with provenance.
func UpdatePerson(db *gorm.DB, actor Actor, id uuid.UUID, in UpdatePersonInput) ([]FieldWriteResult, error) {
	var results []FieldWriteResult
	err := inTx(db, actor.TenantID, "", func(tx *gorm.DB) error {
		c, err := loadContact(tx, actor.TenantID, id, true)
		if err != nil {
			return err
		}
		vals := []FieldInput{}
		for f, v := range in.Fields {
			spec, ok := personFields[f]
			if !ok {
				return invalid("unknown person field %q", f)
			}
			if ContainsMask(v) {
				continue
			}
			if strings.TrimSpace(v) == strings.TrimSpace(*spec.ptr(c)) {
				continue
			}
			vals = append(vals, FieldInput{f, v})
		}
		if in.Interests != nil {
			list := toJSONList(*in.Interests)
			if !ContainsMask(list) && list != c.Interests {
				vals = append(vals, FieldInput{"interests", list})
			}
		}
		sort.Slice(vals, func(i, j int) bool { return vals[i].Field < vals[j].Field })
		if err := checkPersonDuplicateOnEdit(tx, actor, c, vals, in.ConfirmDuplicate); err != nil {
			return err
		}
		first, last := c.FirstName, c.LastName
		for _, v := range vals {
			if v.Field == "first_name" {
				first = v.Value
			}
			if v.Field == "last_name" {
				last = v.Value
			}
		}
		if strings.TrimSpace(first) == "" && strings.TrimSpace(last) == "" {
			return invalid("first name or last name is required")
		}
		src := in.Source
		if src.Type == "" {
			src.Type = SourceManual
		}
		results, err = SaveFieldValues(tx, actor, EntityPerson, id, vals, src)
		if err != nil {
			return err
		}
		if len(vals) == 0 {
			return nil
		}
		names := make([]string, len(vals))
		for i, v := range vals {
			names[i] = v.Field
		}
		return audit(tx, actor, "PROFILE_PERSON_UPDATE", "profiles", id, map[string]interface{}{"fields": names})
	})
	return results, err
}

// ---- person-company links ----

// LinkInput describes a link between a person and a company.
type LinkInput struct {
	ContactID  uuid.UUID
	AccountID  uuid.UUID
	Title      string
	Department string
	StartDate  *time.Time
	EndDate    *time.Time
	IsPrimary  bool
}

func ensureActiveLink(tx *gorm.DB, actor Actor, contactID, accountID uuid.UUID, title string, start *time.Time) error {
	var n int64
	clean(tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND contact_id = ? AND account_id = ? AND end_date IS NULL", actor.TenantID, contactID, accountID).Count(&n)
	if n > 0 {
		return nil
	}
	_, err := addLinkTx(tx, actor, LinkInput{ContactID: contactID, AccountID: accountID, Title: title, StartDate: start})
	return err
}

// AddLink links a person to a company. A person may have several active links.
func AddLink(db *gorm.DB, actor Actor, in LinkInput) (*models.PersonCompanyLink, error) {
	var out *models.PersonCompanyLink
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		l, err := addLinkTx(tx, actor, in)
		out = l
		if err != nil {
			return err
		}
		return audit(tx, actor, "PROFILE_LINK_CREATE", "profiles", in.ContactID, map[string]interface{}{"link_id": l.ID.String(), "company_id": in.AccountID.String()})
	})
	return out, err
}

func addLinkTx(tx *gorm.DB, actor Actor, in LinkInput) (*models.PersonCompanyLink, error) {
	if _, err := loadContact(tx, actor.TenantID, in.ContactID, true); err != nil {
		return nil, err
	}
	if _, err := loadAccountShared(tx, actor.TenantID, in.AccountID); err != nil {
		return nil, err
	}
	in.StartDate, in.EndDate = dateOnly(in.StartDate), dateOnly(in.EndDate)
	if err := checkNotFuture(in.StartDate, in.EndDate); err != nil {
		return nil, err
	}
	if in.StartDate != nil && in.EndDate != nil && in.EndDate.Before(*in.StartDate) {
		return nil, invalid("end date cannot be before start date")
	}
	if in.EndDate == nil {
		var n int64
		clean(tx).Model(&models.PersonCompanyLink{}).
			Where("tenant_id = ? AND contact_id = ? AND account_id = ? AND end_date IS NULL", actor.TenantID, in.ContactID, in.AccountID).Count(&n)
		if n > 0 {
			return nil, invalid("this person is already linked to that company")
		}
	}
	l := models.PersonCompanyLink{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		ContactID:       in.ContactID, AccountID: in.AccountID, Title: in.Title, Department: in.Department,
		StartDate: in.StartDate, EndDate: in.EndDate, IsPrimary: in.IsPrimary && in.EndDate == nil,
	}
	if actor.UserID != uuid.Nil {
		u := actor.UserID
		l.CreatedBy = &u
	}
	if l.IsPrimary {
		if err := clean(tx).Model(&models.PersonCompanyLink{}).
			Where("tenant_id = ? AND contact_id = ? AND is_primary", actor.TenantID, in.ContactID).Update("is_primary", false).Error; err != nil {
			return nil, err
		}
	}
	if err := clean(tx).Create(&l).Error; err != nil {
		return nil, err
	}
	if err := syncPrimary(tx, actor.TenantID, in.ContactID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(l.Title) != "" {
		if _, err := recordProvenance(tx, actor, EntityPerson, l.ContactID, "link_title:"+l.ID.String(), l.Title, SourceManual, l.ID.String(), time.Now()); err != nil {
			return nil, err
		}
	}
	return &l, nil
}

// syncPrimary keeps exactly one active primary link per person and mirrors it
// to contacts.account_id, the legacy "current company" pointer.
func syncPrimary(tx *gorm.DB, tenantID string, contactID uuid.UUID) error {
	var links []models.PersonCompanyLink
	if err := clean(tx).Where("tenant_id = ? AND contact_id = ? AND end_date IS NULL", tenantID, contactID).
		Where("account_id IN (SELECT id FROM accounts WHERE tenant_id = ? AND deleted_at IS NULL AND merged_into_id IS NULL)", tenantID).
		Order("is_primary DESC, created_at DESC").Find(&links).Error; err != nil {
		return err
	}
	if err := clean(tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND contact_id = ? AND end_date IS NOT NULL AND is_primary", tenantID, contactID).
		Update("is_primary", false).Error; err != nil {
		return err
	}
	var primary *uuid.UUID
	if len(links) > 0 {
		p := links[0]
		primary = &p.AccountID
		if err := clean(tx).Model(&models.PersonCompanyLink{}).
			Where("tenant_id = ? AND contact_id = ? AND end_date IS NULL AND id <> ?", tenantID, contactID, p.ID).
			Update("is_primary", false).Error; err != nil {
			return err
		}
		if !p.IsPrimary {
			if err := clean(tx).Model(&models.PersonCompanyLink{}).Where("id = ?", p.ID).Update("is_primary", true).Error; err != nil {
				return err
			}
		}
	}
	return clean(tx).Model(&models.Contact{}).Where("tenant_id = ? AND id = ?", tenantID, contactID).
		UpdateColumn("account_id", primary).Error
}

// EndLinksForCompany ends every active link to a company that is being deleted
// (the rows stay as history) and repoints each affected person's primary company.
func EndLinksForCompany(tx *gorm.DB, tenantID string, accountID uuid.UUID) error {
	var people []uuid.UUID
	if err := clean(tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND account_id = ? AND end_date IS NULL AND deleted_at IS NULL", tenantID, accountID).
		Pluck("contact_id", &people).Error; err != nil {
		return err
	}
	if err := clean(tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND account_id = ? AND end_date IS NULL AND deleted_at IS NULL", tenantID, accountID).
		Updates(map[string]interface{}{"end_date": today(), "is_primary": false}).Error; err != nil {
		return err
	}
	if err := clean(tx).Model(&models.Contact{}).Where("tenant_id = ? AND account_id = ?", tenantID, accountID).
		UpdateColumn("account_id", nil).Error; err != nil {
		return err
	}
	for _, id := range people {
		// the company row is still live inside this transaction; exclude it explicitly
		var links []models.PersonCompanyLink
		if err := clean(tx).Where("tenant_id = ? AND contact_id = ? AND end_date IS NULL AND account_id <> ?", tenantID, id, accountID).
			Where("account_id IN (SELECT id FROM accounts WHERE tenant_id = ? AND deleted_at IS NULL AND merged_into_id IS NULL)", tenantID).
			Order("is_primary DESC, created_at DESC").Find(&links).Error; err != nil {
			return err
		}
		var primary *uuid.UUID
		if len(links) > 0 {
			primary = &links[0].AccountID
			if err := clean(tx).Model(&models.PersonCompanyLink{}).Where("id = ?", links[0].ID).Update("is_primary", true).Error; err != nil {
				return err
			}
		}
		if err := clean(tx).Model(&models.Contact{}).Where("tenant_id = ? AND id = ?", tenantID, id).UpdateColumn("account_id", primary).Error; err != nil {
			return err
		}
	}
	return nil
}

// UpdateLinkInput changes a link. Nil pointers are left alone; ClearEndDate reopens it.
type UpdateLinkInput struct {
	Title        *string
	Department   *string
	StartDate    *time.Time
	EndDate      *time.Time
	ClearEndDate bool
	IsPrimary    *bool
}

// UpdateLink edits a link, for example to end it.
func UpdateLink(db *gorm.DB, actor Actor, linkID uuid.UUID, in UpdateLinkInput) (*models.PersonCompanyLink, error) {
	var out models.PersonCompanyLink
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		// contact row before link row, as the global lock order requires
		if err := clean(tx).Where("tenant_id = ? AND id = ?", actor.TenantID, linkID).First(&out).Error; err != nil {
			return ErrNotFound
		}
		if _, err := loadContact(tx, actor.TenantID, out.ContactID, true); err != nil {
			return err
		}
		if err := lockForUpdate(clean(tx)).Where("tenant_id = ? AND id = ?", actor.TenantID, linkID).First(&out).Error; err != nil {
			return ErrNotFound
		}
		changed := []string{}
		if in.Title != nil && *in.Title != out.Title {
			prev := out
			if err := recordLegacyLinkTitle(tx, actor, &prev); err != nil {
				return err
			}
		}
		if in.Title != nil {
			out.Title = *in.Title
			changed = append(changed, "title")
		}
		if in.Department != nil {
			out.Department = *in.Department
			changed = append(changed, "department")
		}
		if in.StartDate != nil {
			out.StartDate = dateOnly(in.StartDate)
			changed = append(changed, "start_date")
		}
		if in.ClearEndDate {
			out.EndDate = nil
			changed = append(changed, "end_date")
		} else if in.EndDate != nil {
			out.EndDate = dateOnly(in.EndDate)
			changed = append(changed, "end_date")
		}
		if out.StartDate != nil && out.EndDate != nil && out.EndDate.Before(*out.StartDate) {
			return invalid("end date cannot be before start date")
		}
		if err := checkNotFuture(out.StartDate, out.EndDate); err != nil {
			return err
		}
		if out.EndDate == nil {
			var n int64
			clean(tx).Model(&models.PersonCompanyLink{}).
				Where("tenant_id = ? AND contact_id = ? AND account_id = ? AND end_date IS NULL AND id <> ?", actor.TenantID, out.ContactID, out.AccountID, out.ID).Count(&n)
			if n > 0 {
				return invalid("this person already has an active link to that company")
			}
		}
		if in.IsPrimary != nil {
			if *in.IsPrimary && out.EndDate != nil {
				return invalid("an ended link cannot be the primary company")
			}
			out.IsPrimary = *in.IsPrimary
			changed = append(changed, "is_primary")
			if *in.IsPrimary {
				if err := clean(tx).Model(&models.PersonCompanyLink{}).
					Where("tenant_id = ? AND contact_id = ? AND id <> ?", actor.TenantID, out.ContactID, out.ID).Update("is_primary", false).Error; err != nil {
					return err
				}
			}
		}
		if err := clean(tx).Save(&out).Error; err != nil {
			return err
		}
		if in.Title != nil && strings.TrimSpace(out.Title) != "" {
			if _, err := recordProvenance(tx, actor, EntityPerson, out.ContactID, "link_title:"+out.ID.String(), out.Title, SourceManual, out.ID.String(), time.Now()); err != nil {
				return err
			}
		}
		if err := syncPrimary(tx, actor.TenantID, out.ContactID); err != nil {
			return err
		}
		return audit(tx, actor, "PROFILE_LINK_UPDATE", "profiles", out.ContactID, map[string]interface{}{"link_id": out.ID.String(), "fields": changed})
	})
	return &out, err
}

// ChangeJobInput describes a job change.
type ChangeJobInput struct {
	ContactID    uuid.UUID
	FromLinkID   *uuid.UUID // the link that ends; default: the current primary link
	NewCompanyID uuid.UUID
	Title        string
	Department   string
	StartDate    *time.Time // default today; also the end date of the old link
}

// ChangeJobResult reports the ended and started links.
type ChangeJobResult struct {
	EndedLinkID  *uuid.UUID `json:"ended_link_id"`
	NewLinkID    uuid.UUID  `json:"new_link_id"`
	OldCompanyID *uuid.UUID `json:"old_company_id"`
	NewCompanyID uuid.UUID  `json:"new_company_id"`
}

// ChangeJob ends the old link, starts the new one and records the change on
// both companies' timelines. It is one transaction: either all of it happens or none.
func ChangeJob(db *gorm.DB, actor Actor, in ChangeJobInput) (*ChangeJobResult, error) {
	var res ChangeJobResult
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		if _, err := loadContact(tx, actor.TenantID, in.ContactID, true); err != nil {
			return err
		}
		newCo, err := loadAccountShared(tx, actor.TenantID, in.NewCompanyID)
		if err != nil {
			return err
		}
		start := today()
		if in.StartDate != nil {
			start = *dateOnly(in.StartDate)
		}
		if err := checkNotFuture(&start, nil); err != nil {
			return err
		}
		var old models.PersonCompanyLink
		q := clean(tx).Where("tenant_id = ? AND contact_id = ? AND end_date IS NULL", actor.TenantID, in.ContactID)
		if in.FromLinkID != nil {
			q = q.Where("id = ?", *in.FromLinkID)
		} else {
			q = q.Order("is_primary DESC, created_at DESC")
		}
		hasOld := q.First(&old).Error == nil
		if in.FromLinkID != nil && !hasOld {
			return invalid("the link to end was not found or has already ended")
		}
		var oldName string
		if hasOld {
			if old.AccountID == in.NewCompanyID {
				return invalid("the new company is the same as the current one")
			}
			if old.StartDate != nil && start.Before(*old.StartDate) {
				return invalid("the new start date is before the old link started")
			}
			// an old link whose title was never attributed gets a provenance row before it ends
			if err := recordLegacyLinkTitle(tx, actor, &old); err != nil {
				return err
			}
			if err := clean(tx).Model(&old).Updates(map[string]interface{}{"end_date": start, "is_primary": false}).Error; err != nil {
				return err
			}
			var oa models.Account
			if clean(tx).Unscoped().Where("id = ?", old.AccountID).First(&oa).Error == nil {
				oldName = oa.Name
			}
			res.EndedLinkID, res.OldCompanyID = &old.ID, &old.AccountID
		}
		l, err := addLinkTx(tx, actor, LinkInput{ContactID: in.ContactID, AccountID: in.NewCompanyID, Title: in.Title, Department: in.Department, StartDate: &start, IsPrimary: true})
		if err != nil {
			return err
		}
		res.NewLinkID, res.NewCompanyID = l.ID, in.NewCompanyID
		if strings.TrimSpace(in.Title) != "" {
			if _, err := SaveFieldValue(tx, actor, EntityPerson, in.ContactID, "title", in.Title, SourceInput{Type: SourceManual}); err != nil {
				return err
			}
		}
		if hasOld {
			if _, err := addInteractionTx(tx, actor, InteractionInput{ContactID: &in.ContactID, AccountID: &old.AccountID, Kind: "JOB_CHANGE", Summary: "Left " + oldName + " for " + newCo.Name, OccurredAt: start}); err != nil {
				return err
			}
		}
		if _, err := addInteractionTx(tx, actor, InteractionInput{ContactID: &in.ContactID, AccountID: &in.NewCompanyID, Kind: "JOB_CHANGE", Summary: "Joined " + newCo.Name, OccurredAt: start}); err != nil {
			return err
		}
		return audit(tx, actor, "PROFILE_JOB_CHANGE", "profiles", in.ContactID, map[string]interface{}{"from_company_id": res.OldCompanyID, "to_company_id": in.NewCompanyID.String()})
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// ---- timeline ----

// InteractionInput is one timeline entry.
type InteractionInput struct {
	ContactID  *uuid.UUID
	AccountID  *uuid.UUID
	Kind       string
	Summary    string
	SourceType string
	SourceRef  string
	OccurredAt time.Time
	DealID     *uuid.UUID // set when the entry belongs to a deal's timeline (modules/deals)
}

// AddInteraction records a user or capture-flow interaction on a person and/or company.
func AddInteraction(db *gorm.DB, actor Actor, in InteractionInput) (*models.ProfileInteraction, error) {
	if !oneOf(in.Kind, manualInteractionKinds) {
		return nil, invalid("invalid interaction kind %q", in.Kind)
	}
	if strings.TrimSpace(in.Summary) == "" {
		return nil, invalid("summary is required")
	}
	if ContainsMask(in.Summary) {
		return nil, invalid("masked values cannot be saved")
	}
	var out *models.ProfileInteraction
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		row, err := addInteractionTx(tx, actor, in)
		out = row
		if err != nil {
			return err
		}
		id := in.ContactID
		if id == nil {
			id = in.AccountID
		}
		return audit(tx, actor, "PROFILE_TIMELINE_ADD", "profiles", *id, map[string]interface{}{"interaction_id": row.ID.String(), "kind": in.Kind})
	})
	return out, err
}

func addInteractionTx(tx *gorm.DB, actor Actor, in InteractionInput) (*models.ProfileInteraction, error) {
	if in.ContactID == nil && in.AccountID == nil {
		return nil, invalid("a person or company is required")
	}
	if in.ContactID != nil {
		if _, err := loadContactShared(tx, actor.TenantID, *in.ContactID); err != nil {
			return nil, err
		}
	}
	if in.AccountID != nil {
		if _, err := loadAccountShared(tx, actor.TenantID, *in.AccountID); err != nil {
			return nil, err
		}
	}
	if in.OccurredAt.IsZero() {
		in.OccurredAt = time.Now().UTC()
	}
	row := models.ProfileInteraction{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		ContactID:       in.ContactID, AccountID: in.AccountID, Kind: in.Kind, Summary: strings.TrimSpace(in.Summary),
		SourceType: in.SourceType, SourceRef: in.SourceRef, OccurredAt: in.OccurredAt, DealID: in.DealID,
	}
	if actor.UserID != uuid.Nil {
		u := actor.UserID
		row.CreatedBy = &u
	}
	if err := clean(tx).Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// AddEventTx records an entry written by another module inside its own
// transaction: a manual kind or SYSTEM. It takes no advisory lock and writes no
// audit row; the caller does both as its own flow requires.
func AddEventTx(tx *gorm.DB, actor Actor, in InteractionInput) (*models.ProfileInteraction, error) {
	if in.Kind != "SYSTEM" && !oneOf(in.Kind, manualInteractionKinds) {
		return nil, invalid("invalid interaction kind %q", in.Kind)
	}
	if strings.TrimSpace(in.Summary) == "" {
		return nil, invalid("summary is required")
	}
	return addInteractionTx(tx, actor, in)
}

// EnsureLinkForContact keeps the person-company link in step with the legacy
// contact.account_id pointer for code that writes contacts directly (the old
// accounts endpoints). It creates an active link when none exists, keeps the
// title in sync and records where each link title came from, and does not
// write an audit entry.
func EnsureLinkForContact(tx *gorm.DB, actor Actor, contactID, accountID uuid.UUID, title, department string) error {
	tenantID := actor.TenantID
	title = strings.TrimSpace(title)
	var l models.PersonCompanyLink
	err := clean(tx).Where("tenant_id = ? AND contact_id = ? AND account_id = ? AND end_date IS NULL", tenantID, contactID, accountID).First(&l).Error
	if err == nil {
		oldTitle := l.Title
		if l.Title != title || l.Department != department {
			// the title being replaced may be legacy data: keep it in the history first
			if err := recordLegacyLinkTitle(tx, actor, &l); err != nil {
				return err
			}
			if err := clean(tx).Model(&l).Updates(map[string]interface{}{"title": title, "department": department}).Error; err != nil {
				return err
			}
			if title != oldTitle { // an empty title records that it was cleared
				if _, err := recordProvenance(tx, actor, EntityPerson, contactID, "link_title:"+l.ID.String(), title, SourceManual, l.ID.String(), time.Now()); err != nil {
					return err
				}
			}
		}
		return syncPrimary(tx, tenantID, contactID)
	}
	start := today()
	l = models.PersonCompanyLink{
		TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
		ContactID:       contactID, AccountID: accountID, Title: title, Department: department, StartDate: &start, IsPrimary: true,
	}
	if actor.UserID != uuid.Nil {
		u := actor.UserID
		l.CreatedBy = &u
	}
	if err := clean(tx).Model(&models.PersonCompanyLink{}).Where("tenant_id = ? AND contact_id = ? AND is_primary", tenantID, contactID).Update("is_primary", false).Error; err != nil {
		return err
	}
	if err := clean(tx).Create(&l).Error; err != nil {
		return err
	}
	if title != "" {
		if _, err := recordProvenance(tx, actor, EntityPerson, contactID, "link_title:"+l.ID.String(), title, SourceManual, l.ID.String(), time.Now()); err != nil {
			return err
		}
	}
	return syncPrimary(tx, tenantID, contactID)
}

// recordLegacyLinkTitle gives a link title that has no provenance row (it was
// written before provenance existed, or by code that did not record it) one of
// type IMPORT, so replacing or ending the link does not leave the old title unattributed.
func recordLegacyLinkTitle(tx *gorm.DB, actor Actor, l *models.PersonCompanyLink) error {
	if strings.TrimSpace(l.Title) == "" {
		return nil
	}
	var n int64
	if err := clean(tx).Model(&models.ProfileFieldValue{}).
		Where("tenant_id = ? AND entity_type = ? AND entity_id = ? AND field = ?", actor.TenantID, EntityPerson, l.ContactID, "link_title:"+l.ID.String()).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	at := l.CreatedAt
	if at.IsZero() {
		at = time.Now()
	}
	_, err := recordProvenance(tx, actor, EntityPerson, l.ContactID, "link_title:"+l.ID.String(), l.Title, SourceImport, l.ID.String(), at)
	return err
}

// checkPersonDuplicateOnEdit refuses an edit that gives a person an email or
// phone another person already has, unless the editor confirmed it. Viewers who
// may not see contact details are not checked: the answer would reveal them.
func checkPersonDuplicateOnEdit(tx *gorm.DB, actor Actor, c *models.Contact, vals []FieldInput, confirmed bool) error {
	if confirmed {
		return nil
	}
	email, phone, touched := c.Email, c.Phone, false
	for _, v := range vals {
		switch v.Field {
		case "email":
			email, touched = v.Value, true
		case "phone":
			phone, touched = v.Value, true
		}
	}
	if !touched {
		return nil
	}
	if actor.Masked() {
		// the answer would reveal hidden details, so the pair is queued for someone who may see them
		return queueDetailDuplicates(tx, actor, EntityPerson, c.ID, PersonMatchInput{FirstName: c.FirstName, LastName: c.LastName, Email: email, Phone: phone}, CompanyMatchInput{})
	}
	m, err := MatchPerson(tx, actor.TenantID, PersonMatchInput{FirstName: c.FirstName, LastName: c.LastName, Email: email, Phone: phone, ExcludeID: &c.ID})
	if err != nil {
		return err
	}
	for _, cand := range m.Candidates {
		for _, r := range cand.Reasons {
			if r == ReasonEmail || r == ReasonPhone || r == ReasonPhoneOtherName {
				return fmt.Errorf("%w: %s already has this email address or phone number. Save again with confirm_duplicate to keep both", ErrConflict, cand.Name)
			}
		}
	}
	return nil
}

// checkNotFuture refuses a job that starts or ends after today: a link records what has happened.
func checkNotFuture(start, end *time.Time) error {
	t := today()
	if start != nil && start.After(t) {
		return invalid("the start date cannot be in the future")
	}
	if end != nil && end.After(t) {
		return invalid("the end date cannot be in the future")
	}
	return nil
}
