package accounts

import (
	"backend/global"
	"backend/models"
	"backend/modules/profiles"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type service struct {
	app *global.App
}

var _ Service = (*service)(nil)

// Enum validators
func validateLifecycleStage(stage string) error {
	if stage == "" {
		return nil
	}
	switch stage {
	case "LEAD", "PROSPECT", "CUSTOMER", "CHURNED":
		return nil
	}
	return errors.New("invalid lifecycle stage")
}

func validateStrategicTier(tier string) error {
	if tier == "" {
		return nil
	}
	switch tier {
	case "BRONZE", "SILVER", "GOLD", "PLATINUM":
		return nil
	}
	return errors.New("invalid strategic tier")
}

func validateStatus(status string) error {
	if status == "" {
		return nil
	}
	switch status {
	case "ACTIVE", "INACTIVE":
		return nil
	}
	return errors.New("invalid status")
}

func validateSeniority(seniority string) error {
	if seniority == "" {
		return nil
	}
	switch seniority {
	case "C_LEVEL", "VP", "DIRECTOR", "MANAGER", "STAFF":
		return nil
	}
	return errors.New("invalid seniority")
}

func validateBuyingRole(role string) error {
	if role == "" {
		return nil
	}
	switch role {
	case "DECISION_MAKER", "ECONOMIC_BUYER", "CHAMPION", "INFLUENCER", "GATEKEEPER", "USER", "PROCUREMENT", "BLOCKER":
		return nil
	}
	return errors.New("invalid buying role")
}

// Request validators
func validateAccountReq(req CreateAccountRequest) error {
	if req.Name == "" {
		return errors.New("account name is required")
	}
	if req.RegistrationNumber == "" && req.TaxNumber == "" && req.Website == "" && req.Email == "" && req.Phone == "" {
		return errors.New("at least one identifier (RegistrationNumber, TaxNumber, Website, Email, or Phone) is required")
	}
	if err := validateLifecycleStage(req.LifecycleStage); err != nil {
		return err
	}
	if err := validateStrategicTier(req.StrategicTier); err != nil {
		return err
	}
	if err := validateStatus(req.Status); err != nil {
		return err
	}
	return nil
}

func validateContactReq(req CreateContactRequest) error {
	if req.FirstName == "" && req.LastName == "" {
		return errors.New("first name or last name is required")
	}
	if req.Email == "" {
		return errors.New("email is required")
	}
	if err := validateSeniority(req.Seniority); err != nil {
		return err
	}
	if err := validateBuyingRole(req.BuyingRole); err != nil {
		return err
	}
	if err := validateStatus(req.Status); err != nil {
		return err
	}
	return nil
}

func validateBusinessUnitReq(req CreateBusinessUnitRequest) error {
	if req.Name == "" {
		return errors.New("business unit name is required")
	}
	return nil
}

// Entity DTO mappers
func mapToAccountDTO(account *models.Account) *AccountDTO {
	if account == nil {
		return nil
	}

	tags := []string{}
	if account.Tags != "" {
		_ = json.Unmarshal([]byte(account.Tags), &tags)
	}

	var ownerIDStr *string
	var ownerName string
	if account.OwnerID != nil {
		s := account.OwnerID.String()
		ownerIDStr = &s
		if account.Owner != nil {
			ownerName = fmt.Sprintf("%s %s", account.Owner.FirstName, account.Owner.LastName)
		}
	}

	var parentAccountIDStr *string
	var parentAccountName string
	if account.ParentAccountID != nil {
		s := account.ParentAccountID.String()
		parentAccountIDStr = &s
		if account.ParentAccount != nil {
			parentAccountName = account.ParentAccount.Name
		}
	}

	contacts := []ContactDTO{}
	for _, c := range account.Contacts {
		contacts = append(contacts, *mapToContactDTO(&c))
	}

	bus := []BusinessUnitDTO{}
	for _, bu := range account.BusinessUnits {
		bus = append(bus, *mapToBusinessUnitDTO(&bu))
	}

	return &AccountDTO{
		ID:                 account.ID.String(),
		CreatedAt:          account.CreatedAt,
		UpdatedAt:          account.UpdatedAt,
		Name:               account.Name,
		LegalName:          account.LegalName,
		RegistrationNumber: account.RegistrationNumber,
		TaxNumber:          account.TaxNumber,
		Website:            account.Website,
		Industry:           account.Industry,
		SubSector:          account.SubSector,
		EmployeeCount:      account.EmployeeCount,
		AnnualRevenue:      account.AnnualRevenue,
		LifecycleStage:     account.LifecycleStage,
		StrategicTier:      account.StrategicTier,
		IsStrategicAccount: account.IsStrategicAccount,
		OwnerID:            ownerIDStr,
		OwnerName:          ownerName,
		ParentAccountID:    parentAccountIDStr,
		ParentAccountName:  parentAccountName,
		Address:            account.Address,
		District:           account.District,
		Province:           account.Province,
		Country:            account.Country,
		Phone:              account.Phone,
		Email:              account.Email,
		Tags:               tags,
		Notes:              account.Notes,
		Status:             account.Status,
		Contacts:           contacts,
		BusinessUnits:      bus,
	}
}

func mapToContactDTO(c *models.Contact) *ContactDTO {
	if c == nil {
		return nil
	}
	var accountName string
	if c.Account != nil {
		accountName = c.Account.Name
	}
	accountID := ""
	if c.AccountID != nil {
		accountID = c.AccountID.String()
	}
	return &ContactDTO{
		ID:          c.ID.String(),
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
		AccountID:   accountID,
		AccountName: accountName,
		FirstName:   c.FirstName,
		LastName:    c.LastName,
		JobTitle:    c.JobTitle,
		Department:  c.Department,
		Email:       c.Email,
		Phone:       c.Phone,
		Mobile:      c.Mobile,
		LinkedInURL: c.LinkedInURL,
		Seniority:   c.Seniority,
		BuyingRole:  c.BuyingRole,
		IsPrimary:   c.IsPrimary,
		Notes:       c.Notes,
		Status:      c.Status,
	}
}

func mapToBusinessUnitDTO(bu *models.BusinessUnit) *BusinessUnitDTO {
	if bu == nil {
		return nil
	}
	var headContactName string
	var headContactIDStr *string
	if bu.HeadContactID != nil {
		s := bu.HeadContactID.String()
		headContactIDStr = &s
		if bu.HeadContact != nil {
			headContactName = fmt.Sprintf("%s %s", bu.HeadContact.FirstName, bu.HeadContact.LastName)
		}
	}
	return &BusinessUnitDTO{
		ID:              bu.ID.String(),
		CreatedAt:       bu.CreatedAt,
		UpdatedAt:       bu.UpdatedAt,
		AccountID:       bu.AccountID.String(),
		Name:            bu.Name,
		Description:     bu.Description,
		Region:          bu.Region,
		HeadContactID:   headContactIDStr,
		HeadContactName: headContactName,
	}
}

// validateRefs makes sure the owner and parent company belong to the tenant, so
// another tenant's ids can neither be stored nor read back through Preload.
func validateRefs(db *gorm.DB, tenantID string, ownerID, parentID, selfID *uuid.UUID) error {
	fresh := db.Session(&gorm.Session{NewDB: true})
	if ownerID != nil {
		var n int64
		fresh.Model(&models.User{}).Where("tenant_id = ? AND id = ?", tenantID, *ownerID).Count(&n)
		if n == 0 {
			return errors.New("invalid owner_id: no such user")
		}
	}
	if parentID != nil {
		if selfID != nil && *parentID == *selfID {
			return errors.New("a company cannot be its own parent")
		}
		var n int64
		fresh.Model(&models.Account{}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, *parentID).Count(&n)
		if n == 0 {
			return errors.New("invalid parent_account_id: no such company")
		}
	}
	return nil
}

// Service Implementation
// DuplicateError is returned when a write would create a record that looks like an
// existing one. The handler answers 409 with the matches; sending the request again
// with confirm_create set creates it anyway.
type DuplicateError struct {
	Entity string
	Match  *profiles.MatchResult
}

func (e *DuplicateError) Error() string { return "this " + e.Entity + " looks like an existing record" }

func parseOptionalID(v *string, name string) (*uuid.UUID, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	uid, err := uuid.Parse(*v)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %w", name, err)
	}
	return &uid, nil
}

// Writes below go through the profiles functions, so duplicate matching, field
// provenance and the audit trail apply to the old endpoints as well. Only columns
// ProfileIQ does not track (tier, headcount, revenue, tags, status, owner) are set directly.

func (s *service) CreateAccount(db *gorm.DB, actor profiles.Actor, tenantID string, req CreateAccountRequest) (*AccountDTO, error) {
	if err := validateAccountReq(req); err != nil {
		return nil, err
	}
	ownerID, err := parseOptionalID(req.OwnerID, "owner_id")
	if err != nil {
		return nil, err
	}
	parentID, err := parseOptionalID(req.ParentAccountID, "parent_account_id")
	if err != nil {
		return nil, err
	}
	if err := validateRefs(db, tenantID, ownerID, parentID, nil); err != nil {
		return nil, err
	}
	actor.TenantID = tenantID

	res, err := profiles.CreateCompany(db, actor, profiles.CompanyInput{
		Name: req.Name, LegalName: req.LegalName, Website: req.Website, Industry: req.Industry, LifecycleStage: req.LifecycleStage,
		Address: req.Address, District: req.District, Province: req.Province, Country: req.Country,
		Phone: req.Phone, Email: req.Email, Notes: req.Notes, RegistrationNumber: req.RegistrationNumber, TaxNumber: req.TaxNumber,
		ParentID: parentID,
	}, profiles.CreateOptions{ConfirmCreate: req.ConfirmCreate, Source: profiles.SourceInput{Type: profiles.SourceManual}})
	if err != nil {
		return nil, err
	}
	if res.Outcome == profiles.OutcomePossible {
		return nil, &DuplicateError{Entity: "company", Match: res.Match}
	}

	if res.Outcome == profiles.OutcomeCreated {
		tagsJSON := "[]"
		if len(req.Tags) > 0 {
			if b, err := json.Marshal(req.Tags); err == nil {
				tagsJSON = string(b)
			}
		}
		status, tier := req.Status, req.StrategicTier
		if status == "" {
			status = "ACTIVE"
		}
		if tier == "" {
			tier = "BRONZE"
		}
		if err := db.Session(&gorm.Session{NewDB: true}).Model(&models.Account{}).Where("tenant_id = ? AND id = ?", tenantID, res.ID).Updates(map[string]interface{}{
			"sub_sector": req.SubSector, "employee_count": req.EmployeeCount, "annual_revenue": req.AnnualRevenue,
			"strategic_tier": tier, "is_strategic_account": req.IsStrategicAccount, "owner_id": ownerID, "tags": tagsJSON, "status": status,
		}).Error; err != nil {
			return nil, err
		}
	}

	account := &models.Account{}
	if err := db.Preload("Owner").Preload("ParentAccount").First(account, "id = ?", res.ID).Error; err != nil {
		return nil, err
	}
	return mapToAccountDTO(account), nil
}

func (s *service) GetAccount(db *gorm.DB, id string) (*AccountDTO, error) {
	account := &models.Account{}
	if err := db.Preload("Owner").
		Preload("ParentAccount").
		Preload("BusinessUnits.HeadContact").
		First(account, "id = ?", id).Error; err != nil {
		return nil, err
	}
	// people are found through their company links, not only the legacy pointer
	if err := contactsOfAccount(db.Preload("Account"), account.ID).Find(&account.Contacts).Error; err != nil {
		return nil, err
	}
	dto := mapToAccountDTO(account)
	for i := range dto.Contacts {
		dto.Contacts[i].AccountID, dto.Contacts[i].AccountName = account.ID.String(), account.Name
	}
	return dto, nil
}

func (s *service) ListAccounts(db *gorm.DB, search, lifecycleStage, industry, ownerID string, page, pageSize int, searchSensitive bool) ([]*AccountDTO, int64, error) {
	var accounts []*models.Account
	var total int64

	query := db.Model(&models.Account{})

	if search != "" {
		searchPattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search) + "%"
		if searchSensitive {
			query = query.Where("(name ILIKE ? OR legal_name ILIKE ? OR registration_number ILIKE ? OR email ILIKE ?)", searchPattern, searchPattern, searchPattern, searchPattern)
		} else {
			// email is masked for this viewer, so it must not be searchable either
			query = query.Where("(name ILIKE ? OR legal_name ILIKE ? OR registration_number ILIKE ?)", searchPattern, searchPattern, searchPattern)
		}
	}

	if lifecycleStage != "" {
		query = query.Where("lifecycle_stage = ?", lifecycleStage)
	}

	if industry != "" {
		query = query.Where("industry = ?", industry)
	}

	if ownerID != "" {
		query = query.Where("owner_id = ?", ownerID)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if page > 0 && pageSize > 0 {
		offset := (page - 1) * pageSize
		query = query.Offset(offset).Limit(pageSize)
	}

	if err := query.Preload("Owner").Preload("ParentAccount").Find(&accounts).Error; err != nil {
		return nil, 0, err
	}

	results := make([]*AccountDTO, len(accounts))
	for i, acc := range accounts {
		results[i] = mapToAccountDTO(acc)
	}

	return results, total, nil
}

func (s *service) UpdateAccount(db *gorm.DB, actor profiles.Actor, id string, req CreateAccountRequest) (*AccountDTO, error) {
	if err := validateAccountReq(req); err != nil {
		return nil, err
	}
	account := &models.Account{}
	if err := db.First(account, "id = ?", id).Error; err != nil {
		return nil, err
	}
	ownerID, err := parseOptionalID(req.OwnerID, "owner_id")
	if err != nil {
		return nil, err
	}
	parentID, err := parseOptionalID(req.ParentAccountID, "parent_account_id")
	if err != nil {
		return nil, err
	}
	if err := validateRefs(db, account.TenantID, ownerID, parentID, &account.ID); err != nil {
		return nil, err
	}
	actor.TenantID = account.TenantID

	fields := map[string]string{
		"name": req.Name, "legal_name": req.LegalName, "registration_number": req.RegistrationNumber, "tax_number": req.TaxNumber,
		"website": req.Website, "industry": req.Industry, "address": req.Address, "district": req.District,
		"province": req.Province, "country": req.Country, "phone": req.Phone, "email": req.Email, "notes": req.Notes,
	}
	if req.LifecycleStage != "" {
		fields["lifecycle_stage"] = req.LifecycleStage
	}
	parent := ""
	if parentID != nil {
		parent = parentID.String()
	}
	if _, err := profiles.UpdateCompany(db, actor, account.ID, profiles.UpdateCompanyInput{
		Fields: fields, ParentID: &parent, ConfirmDuplicate: req.ConfirmCreate,
		Source: profiles.SourceInput{Type: profiles.SourceManual},
	}); err != nil {
		return nil, err
	}

	tagsJSON := "[]"
	if len(req.Tags) > 0 {
		if b, err := json.Marshal(req.Tags); err == nil {
			tagsJSON = string(b)
		}
	}
	upd := map[string]interface{}{
		"sub_sector": req.SubSector, "employee_count": req.EmployeeCount, "annual_revenue": req.AnnualRevenue,
		"is_strategic_account": req.IsStrategicAccount, "owner_id": ownerID, "tags": tagsJSON,
	}
	if req.StrategicTier != "" {
		upd["strategic_tier"] = req.StrategicTier
	}
	if req.Status != "" {
		upd["status"] = req.Status
	}
	if err := db.Session(&gorm.Session{NewDB: true}).Model(&models.Account{}).Where("tenant_id = ? AND id = ?", account.TenantID, account.ID).Updates(upd).Error; err != nil {
		return nil, err
	}

	if err := db.Preload("Owner").Preload("ParentAccount").First(account, "id = ?", account.ID).Error; err != nil {
		return nil, err
	}
	return mapToAccountDTO(account), nil
}

// DeleteAccount removes the company only. People, their links, timeline and
// documents are kept: the primary-company pointer of its people is cleared, and
// the link rows stay as history.
func (s *service) DeleteAccount(db *gorm.DB, id string) error {
	uid, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("invalid account id: %w", err)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var acc models.Account
		if err := tx.First(&acc, "id = ?", uid).Error; err != nil {
			return err
		}
		if err := profiles.LockWrites(tx.Session(&gorm.Session{NewDB: true}), acc.TenantID); err != nil {
			return err
		}
		if err := profiles.EndLinksForCompany(tx, acc.TenantID, uid); err != nil {
			return err
		}
		return tx.Delete(&models.Account{}, "id = ?", uid).Error
	})
}

// contactsOfAccount selects the people currently linked to a company, plus
// anyone whose legacy primary pointer still names it.
func contactsOfAccount(db *gorm.DB, accountID uuid.UUID) *gorm.DB {
	return db.Model(&models.Contact{}).Where(
		"(id IN (SELECT contact_id FROM person_company_links WHERE account_id = ? AND end_date IS NULL AND deleted_at IS NULL) OR account_id = ?)",
		accountID, accountID)
}

func (s *service) CreateContact(db *gorm.DB, actor profiles.Actor, tenantID string, accountID string, req CreateContactRequest) (*ContactDTO, error) {
	if err := validateContactReq(req); err != nil {
		return nil, err
	}
	accUID, err := uuid.Parse(accountID)
	if err != nil {
		return nil, fmt.Errorf("invalid account_id: %w", err)
	}
	if err := db.First(&models.Account{}, "id = ?", accUID).Error; err != nil {
		return nil, fmt.Errorf("account not found: %w", err)
	}
	actor.TenantID = tenantID

	res, err := profiles.CreatePerson(db, actor, profiles.PersonInput{
		FirstName: req.FirstName, LastName: req.LastName, Title: req.JobTitle, Department: req.Department,
		Seniority: req.Seniority, BuyingRole: req.BuyingRole, Email: req.Email, Phone: req.Phone,
		LinkedInURL: req.LinkedInURL, Notes: req.Notes, CompanyID: &accUID,
	}, profiles.CreateOptions{ConfirmCreate: req.ConfirmCreate, Source: profiles.SourceInput{Type: profiles.SourceManual}})
	if err != nil {
		return nil, err
	}
	if res.Outcome == profiles.OutcomePossible {
		return nil, &DuplicateError{Entity: "person", Match: res.Match}
	}

	if res.Outcome == profiles.OutcomeCreated {
		if strings.TrimSpace(req.Mobile) != "" {
			if _, err := profiles.UpdatePerson(db, actor, res.ID, profiles.UpdatePersonInput{Fields: map[string]string{"mobile": req.Mobile}, Source: profiles.SourceInput{Type: profiles.SourceManual}}); err != nil {
				return nil, err
			}
		}
		status := req.Status
		if status == "" {
			status = "ACTIVE"
		}
		if err := db.Session(&gorm.Session{NewDB: true}).Model(&models.Contact{}).Where("tenant_id = ? AND id = ?", tenantID, res.ID).
			Updates(map[string]interface{}{"is_primary": req.IsPrimary, "status": status}).Error; err != nil {
			return nil, err
		}
		if req.IsPrimary {
			db.Session(&gorm.Session{NewDB: true}).Model(&models.Contact{}).Where("tenant_id = ? AND account_id = ? AND id != ?", tenantID, accUID, res.ID).Update("is_primary", false)
		}
	}

	contact := &models.Contact{}
	if err := db.Preload("Account").First(contact, "id = ?", res.ID).Error; err != nil {
		return nil, err
	}
	return mapToContactDTO(contact), nil
}

func (s *service) ListContacts(db *gorm.DB, accountID string) ([]*ContactDTO, error) {
	var contacts []*models.Contact
	query := db.Model(&models.Contact{}).Preload("Account")
	var account *models.Account
	if accountID != "" {
		accUID, err := uuid.Parse(accountID)
		if err != nil {
			return nil, fmt.Errorf("invalid account_id: %w", err)
		}
		account = &models.Account{}
		if err := db.First(account, "id = ?", accUID).Error; err != nil {
			return nil, err
		}
		query = contactsOfAccount(db.Preload("Account"), accUID)
	}

	if err := query.Find(&contacts).Error; err != nil {
		return nil, err
	}

	results := make([]*ContactDTO, len(contacts))
	for i, c := range contacts {
		results[i] = mapToContactDTO(c)
		if account != nil {
			// a person may work at several companies: show the one being listed
			results[i].AccountID, results[i].AccountName = account.ID.String(), account.Name
		}
	}
	return results, nil
}

func (s *service) UpdateContact(db *gorm.DB, actor profiles.Actor, id string, req CreateContactRequest) (*ContactDTO, error) {
	if err := validateContactReq(req); err != nil {
		return nil, err
	}
	contact := &models.Contact{}
	if err := db.First(contact, "id = ?", id).Error; err != nil {
		return nil, err
	}
	actor.TenantID = contact.TenantID

	fields := map[string]string{
		"first_name": req.FirstName, "last_name": req.LastName, "title": req.JobTitle, "department": req.Department,
		"email": req.Email, "phone": req.Phone, "mobile": req.Mobile, "linkedin_url": req.LinkedInURL, "notes": req.Notes,
	}
	if req.Seniority != "" {
		fields["seniority"] = req.Seniority
	}
	if req.BuyingRole != "" {
		fields["buying_role"] = req.BuyingRole
	}
	if _, err := profiles.UpdatePerson(db, actor, contact.ID, profiles.UpdatePersonInput{
		Fields: fields, ConfirmDuplicate: req.ConfirmCreate, Source: profiles.SourceInput{Type: profiles.SourceManual},
	}); err != nil {
		return nil, err
	}

	upd := map[string]interface{}{"is_primary": req.IsPrimary}
	if req.Status != "" {
		upd["status"] = req.Status
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Session(&gorm.Session{NewDB: true}).Model(&models.Contact{}).Where("tenant_id = ? AND id = ?", contact.TenantID, contact.ID).Updates(upd).Error; err != nil {
			return err
		}
		if contact.AccountID != nil {
			return profiles.EnsureLinkForContact(tx, contact.TenantID, contact.ID, *contact.AccountID, req.JobTitle, req.Department)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if req.IsPrimary && contact.AccountID != nil {
		db.Session(&gorm.Session{NewDB: true}).Model(&models.Contact{}).Where("tenant_id = ? AND account_id = ? AND id != ?", contact.TenantID, *contact.AccountID, contact.ID).Update("is_primary", false)
	}

	if err := db.Preload("Account").First(contact, "id = ?", contact.ID).Error; err != nil {
		return nil, err
	}
	return mapToContactDTO(contact), nil
}

func (s *service) DeleteContact(db *gorm.DB, id string) error {
	return db.Delete(&models.Contact{}, "id = ?", id).Error
}

func (s *service) CreateBusinessUnit(db *gorm.DB, tenantID string, accountID string, req CreateBusinessUnitRequest) (*BusinessUnitDTO, error) {
	if err := validateBusinessUnitReq(req); err != nil {
		return nil, err
	}

	accUID, err := uuid.Parse(accountID)
	if err != nil {
		return nil, fmt.Errorf("invalid account_id: %w", err)
	}

	if err := db.First(&models.Account{}, "id = ?", accUID).Error; err != nil {
		return nil, fmt.Errorf("account not found: %w", err)
	}

	var headContactID *uuid.UUID
	if req.HeadContactID != nil && *req.HeadContactID != "" {
		uid, err := uuid.Parse(*req.HeadContactID)
		if err != nil {
			return nil, fmt.Errorf("invalid head_contact_id: %w", err)
		}
		var contact models.Contact
		if err := contactsOfAccount(db, accUID).First(&contact, "id = ?", uid).Error; err != nil {
			return nil, fmt.Errorf("head contact not found or does not belong to this account: %w", err)
		}
		headContactID = &uid
	}

	bu := &models.BusinessUnit{
		TenantID:      tenantID,
		AccountID:     accUID,
		Name:          req.Name,
		Description:   req.Description,
		Region:        req.Region,
		HeadContactID: headContactID,
	}

	if err := db.Create(bu).Error; err != nil {
		return nil, err
	}

	db.Preload("HeadContact").First(bu, "id = ?", bu.ID)

	return mapToBusinessUnitDTO(bu), nil
}

func (s *service) ListBusinessUnits(db *gorm.DB, accountID string) ([]*BusinessUnitDTO, error) {
	var bus []*models.BusinessUnit
	query := db.Model(&models.BusinessUnit{}).Preload("HeadContact")
	if accountID != "" {
		accUID, err := uuid.Parse(accountID)
		if err != nil {
			return nil, fmt.Errorf("invalid account_id: %w", err)
		}
		query = query.Where("account_id = ?", accUID)
	}

	if err := query.Find(&bus).Error; err != nil {
		return nil, err
	}

	results := make([]*BusinessUnitDTO, len(bus))
	for i, b := range bus {
		results[i] = mapToBusinessUnitDTO(b)
	}
	return results, nil
}

func (s *service) UpdateBusinessUnit(db *gorm.DB, id string, req CreateBusinessUnitRequest) (*BusinessUnitDTO, error) {
	if err := validateBusinessUnitReq(req); err != nil {
		return nil, err
	}

	bu := &models.BusinessUnit{}
	if err := db.First(bu, "id = ?", id).Error; err != nil {
		return nil, err
	}

	var headContactID *uuid.UUID
	if req.HeadContactID != nil && *req.HeadContactID != "" {
		uid, err := uuid.Parse(*req.HeadContactID)
		if err != nil {
			return nil, fmt.Errorf("invalid head_contact_id: %w", err)
		}
		var contact models.Contact
		if err := contactsOfAccount(db, bu.AccountID).First(&contact, "id = ?", uid).Error; err != nil {
			return nil, fmt.Errorf("head contact not found or does not belong to this account: %w", err)
		}
		headContactID = &uid
	}

	bu.Name = req.Name
	bu.Description = req.Description
	bu.Region = req.Region
	bu.HeadContactID = headContactID

	if err := db.Save(bu).Error; err != nil {
		return nil, err
	}

	db.Preload("HeadContact").First(bu, "id = ?", bu.ID)

	return mapToBusinessUnitDTO(bu), nil
}

func (s *service) DeleteBusinessUnit(db *gorm.DB, id string) error {
	return db.Delete(&models.BusinessUnit{}, "id = ?", id).Error
}
