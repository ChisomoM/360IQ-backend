package profiles

import (
	"time"
	"fmt"
	"encoding/json"
	"strings"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Site is one location of a company.
type Site struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	District string `json:"district"`
	Province string `json:"province"`
	Country  string `json:"country"`
}

func parseSites(s string) []Site {
	out := []Site{}
	if strings.TrimSpace(s) != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	if out == nil {
		out = []Site{}
	}
	return out
}

func sitesJSON(sites []Site) string {
	clean := []Site{}
	for _, s := range sites {
		if strings.TrimSpace(s.Name) == "" && strings.TrimSpace(s.Address) == "" && strings.TrimSpace(s.District) == "" {
			continue
		}
		clean = append(clean, s)
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

// CompanyInput is the data for a new company. Empty strings mean "not provided".
type CompanyInput struct {
	Name               string
	LegalName          string
	Domain             string
	Website            string
	Industry           string
	SizeBand           string
	LifecycleStage     string
	Address            string
	District           string
	Province           string
	Country            string
	Phone              string
	Email              string
	BackgroundNotes    string
	ReputationNotes    string
	Notes              string
	RegistrationNumber string
	TaxNumber          string
	Aliases            []string
	Sites              []Site
	ParentID           *uuid.UUID
}

func (in CompanyInput) fields() []FieldInput {
	vals := []FieldInput{
		{"name", in.Name}, {"legal_name", in.LegalName}, {"domain", in.Domain}, {"website", in.Website},
		{"industry", in.Industry}, {"size_band", in.SizeBand}, {"lifecycle_stage", in.LifecycleStage},
		{"address", in.Address}, {"district", in.District}, {"province", in.Province}, {"country", in.Country},
		{"phone", in.Phone}, {"email", in.Email}, {"background_notes", in.BackgroundNotes},
		{"reputation_notes", in.ReputationNotes}, {"notes", in.Notes},
		{"registration_number", in.RegistrationNumber}, {"tax_number", in.TaxNumber},
	}
	if len(in.Aliases) > 0 {
		vals = append(vals, FieldInput{"aliases", toJSONList(in.Aliases)})
	}
	if len(in.Sites) > 0 {
		if j := sitesJSON(in.Sites); j != "[]" {
			vals = append(vals, FieldInput{"sites", j})
		}
	}
	out := make([]FieldInput, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v.Value) != "" {
			out = append(out, v)
		}
	}
	return out
}

// validateParent checks that parent belongs to the tenant and would not create a cycle.
func validateParent(tx *gorm.DB, tenantID string, self *uuid.UUID, parent uuid.UUID) error {
	if self != nil && *self == parent {
		return invalid("a company cannot be its own parent")
	}
	if _, err := loadAccountShared(tx, tenantID, parent); err != nil {
		return invalid("parent company not found")
	}
	cur := parent
	for i := 0; i < 25 && self != nil; i++ {
		var a models.Account
		if err := clean(tx).Select("id", "parent_account_id").Where("tenant_id = ? AND id = ?", tenantID, cur).First(&a).Error; err != nil || a.ParentAccountID == nil {
			return nil
		}
		if *a.ParentAccountID == *self {
			return invalid("that parent would create a loop")
		}
		cur = *a.ParentAccountID
	}
	return nil
}

// CreateCompany checks for duplicates then creates the company, under the same
// tenant-scoped advisory lock as the other create paths. A strong match (same
// company domain, or same phone with a compatible name) fills the empty fields
// of the existing company instead of creating a new one.
func CreateCompany(db *gorm.DB, actor Actor, in CompanyInput, opts CreateOptions) (*CreateResult, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, invalid("company name is required")
	}
	var result *CreateResult
	err := inTx(db, actor.TenantID, "company", func(tx *gorm.DB) error {
		if in.ParentID != nil {
			if err := validateParent(tx, actor.TenantID, nil, *in.ParentID); err != nil {
				return err
			}
		}
		match, err := MatchCompany(tx, actor.TenantID, CompanyMatchInput{
			Name: in.Name, Website: in.Website, Domain: in.Domain, Email: in.Email, Phone: in.Phone, Aliases: in.Aliases, Masked: actor.Masked(),
		})
		if err != nil {
			return err
		}
		if match.Level == MatchStrong && !opts.ConfirmCreate {
			target := match.Candidates[0].ID
			src := opts.Source
			src.FillOnly = true
			vals := []FieldInput{}
			for _, f := range in.fields() {
				if f.Field != "name" {
					vals = append(vals, f)
				}
			}
			if _, err := SaveFieldValues(tx, actor, EntityCompany, target, vals, src); err != nil {
				return err
			}
			if err := audit(tx, actor, "PROFILE_COMPANY_MATCHED", "profiles", target, map[string]interface{}{"reasons": match.Candidates[0].Reasons}); err != nil {
				return err
			}
			result = &CreateResult{Outcome: OutcomeLinked, ID: target, Match: match}
			return nil
		}
		if match.Level == MatchPossible && !opts.ConfirmCreate {
			result = &CreateResult{Outcome: OutcomePossible, Match: match}
			return nil
		}
		a := models.Account{
			TenantID: actor.TenantID, Status: "ACTIVE", LifecycleStage: "LEAD", StrategicTier: "BRONZE",
			Aliases: "[]", Sites: "[]", Tags: "[]", ParentAccountID: in.ParentID,
		}
		if actor.UserID != uuid.Nil {
			u := actor.UserID
			a.OwnerID = &u
		}
		recomputeAccount(&a)
		if err := clean(tx).Create(&a).Error; err != nil {
			return err
		}
		fields := in.fields()
		if _, err := SaveFieldValues(tx, actor, EntityCompany, a.ID, fields, opts.Source); err != nil {
			return err
		}
		src, _ := opts.Source.normalised()
		if _, err := addInteractionTx(tx, actor, InteractionInput{AccountID: &a.ID, Kind: "SYSTEM", Summary: "Company profile created", SourceType: src.Type, SourceRef: src.Ref}); err != nil {
			return err
		}
		names := make([]string, len(fields))
		for i, f := range fields {
			names[i] = f.Field
		}
		if err := audit(tx, actor, "PROFILE_COMPANY_CREATE", "profiles", a.ID, map[string]interface{}{"fields": names, "confirmed_over_duplicates": match.Level == MatchPossible}); err != nil {
			return err
		}
		if err := queueDetailDuplicates(tx, actor, EntityCompany, a.ID, PersonMatchInput{}, CompanyMatchInput{
			Name: in.Name, Website: in.Website, Domain: in.Domain, Email: in.Email, Phone: in.Phone, Aliases: in.Aliases,
		}); err != nil {
			return err
		}
		result = &CreateResult{Outcome: OutcomeCreated, ID: a.ID, Match: match}
		return nil
	})
	return result, err
}

// UpdateCompanyInput lists the fields to change; absent keys are left alone.
type UpdateCompanyInput struct {
	Fields   map[string]string
	Aliases  *[]string
	Sites    *[]Site
	ParentID *string // "" clears the parent
	Source   SourceInput
	// ConfirmDuplicate saves a domain, phone or email another company already has.
	ConfirmDuplicate bool
}

// UpdateCompany applies confirmed edits with provenance.
func UpdateCompany(db *gorm.DB, actor Actor, id uuid.UUID, in UpdateCompanyInput) ([]FieldWriteResult, error) {
	var results []FieldWriteResult
	err := inTx(db, actor.TenantID, "", func(tx *gorm.DB) error {
		a, err := loadAccount(tx, actor.TenantID, id, true)
		if err != nil {
			return err
		}
		vals := []FieldInput{}
		for f, v := range in.Fields {
			spec, ok := companyFields[f]
			if !ok {
				return invalid("unknown company field %q", f)
			}
			if ContainsMask(v) || strings.TrimSpace(v) == strings.TrimSpace(*spec.ptr(a)) {
				continue
			}
			vals = append(vals, FieldInput{f, v})
		}
		if in.Aliases != nil {
			if list := toJSONList(*in.Aliases); !ContainsMask(list) && list != a.Aliases {
				vals = append(vals, FieldInput{"aliases", list})
			}
		}
		if in.Sites != nil {
			if j := sitesJSON(*in.Sites); !ContainsMask(j) && j != a.Sites {
				vals = append(vals, FieldInput{"sites", j})
			}
		}
		if err := checkCompanyDuplicateOnEdit(tx, actor, a, vals, in.ConfirmDuplicate); err != nil {
			return err
		}
		src := in.Source
		if src.Type == "" {
			src.Type = SourceManual
		}
		results, err = SaveFieldValues(tx, actor, EntityCompany, id, vals, src)
		if err != nil {
			return err
		}
		names := make([]string, len(vals))
		for i, v := range vals {
			names[i] = v.Field
		}
		if in.ParentID != nil {
			var parent *uuid.UUID
			if *in.ParentID != "" {
				p, err := parseID(*in.ParentID)
				if err != nil {
					return err
				}
				if err := validateParent(tx, actor.TenantID, &id, p); err != nil {
					return err
				}
				parent = &p
			}
			if err := clean(tx).Model(&models.Account{}).Where("tenant_id = ? AND id = ?", actor.TenantID, id).UpdateColumn("parent_account_id", parent).Error; err != nil {
				return err
			}
			names = append(names, "parent")
			pv := ""
			if parent != nil {
				pv = parent.String()
			}
			if _, err := recordProvenance(tx, actor, EntityCompany, id, "parent_id", pv, SourceManual, "", time.Now()); err != nil {
				return err
			}
		}
		if len(names) == 0 {
			return nil
		}
		return audit(tx, actor, "PROFILE_COMPANY_UPDATE", "profiles", id, map[string]interface{}{"fields": names})
	})
	return results, err
}

// checkCompanyDuplicateOnEdit is checkPersonDuplicateOnEdit for a company's domain, website, phone and email.
func checkCompanyDuplicateOnEdit(tx *gorm.DB, actor Actor, a *models.Account, vals []FieldInput, confirmed bool) error {
	if confirmed {
		return nil
	}
	// a domain is public, so it is checked for everyone; for an editor who may not
	// see contact details the match ignores phone and email
	in := CompanyMatchInput{Name: a.Name, Website: a.Website, Domain: a.Domain, Email: a.Email, Phone: a.Phone, ExcludeID: &a.ID, Masked: actor.Masked()}
	touched := false
	for _, v := range vals {
		switch v.Field {
		case "domain":
			in.Domain, touched = v.Value, true
		case "website":
			in.Website, touched = v.Value, true
		case "phone":
			in.Phone, touched = v.Value, true
		case "email":
			in.Email, touched = v.Value, true
		}
	}
	if !touched {
		return nil
	}
	m, err := MatchCompany(tx, actor.TenantID, in)
	if err != nil {
		return err
	}
	for _, cand := range m.Candidates {
		for _, r := range cand.Reasons {
			if r == ReasonDomain || r == ReasonPhone || r == ReasonPhoneOtherName {
				return fmt.Errorf("%w: %s already has this domain or phone number. Save again with confirm_duplicate to keep both", ErrConflict, cand.Name)
			}
		}
	}
	return nil
}
