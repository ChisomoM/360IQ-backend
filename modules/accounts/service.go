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
func (s *service) CreateAccount(db *gorm.DB, tenantID string, req CreateAccountRequest) (*AccountDTO, error) {
	if err := validateAccountReq(req); err != nil {
		return nil, err
	}

	var ownerID *uuid.UUID
	if req.OwnerID != nil && *req.OwnerID != "" {
		uid, err := uuid.Parse(*req.OwnerID)
		if err != nil {
			return nil, fmt.Errorf("invalid owner_id: %w", err)
		}
		ownerID = &uid
	}

	var parentAccountID *uuid.UUID
	if req.ParentAccountID != nil && *req.ParentAccountID != "" {
		uid, err := uuid.Parse(*req.ParentAccountID)
		if err != nil {
			return nil, fmt.Errorf("invalid parent_account_id: %w", err)
		}
		parentAccountID = &uid
	}

	if err := validateRefs(db, tenantID, ownerID, parentAccountID, nil); err != nil {
		return nil, err
	}

	tagsJSON := "[]"
	if len(req.Tags) > 0 {
		b, err := json.Marshal(req.Tags)
		if err == nil {
			tagsJSON = string(b)
		}
	}

	lifecycleStage := req.LifecycleStage
	if lifecycleStage == "" {
		lifecycleStage = "LEAD"
	}
	strategicTier := req.StrategicTier
	if strategicTier == "" {
		strategicTier = "BRONZE"
	}
	status := req.Status
	if status == "" {
		status = "ACTIVE"
	}

	account := &models.Account{
		TenantID:           tenantID,
		Name:               req.Name,
		LegalName:          req.LegalName,
		RegistrationNumber: req.RegistrationNumber,
		TaxNumber:          req.TaxNumber,
		Website:            req.Website,
		Industry:           req.Industry,
		SubSector:          req.SubSector,
		EmployeeCount:      req.EmployeeCount,
		AnnualRevenue:      req.AnnualRevenue,
		LifecycleStage:     lifecycleStage,
		StrategicTier:      strategicTier,
		IsStrategicAccount: req.IsStrategicAccount,
		OwnerID:            ownerID,
		ParentAccountID:    parentAccountID,
		Address:            req.Address,
		District:           req.District,
		Province:           req.Province,
		Country:            req.Country,
		Phone:              req.Phone,
		Email:              req.Email,
		Tags:               tagsJSON,
		Notes:              req.Notes,
		Status:             status,
		Aliases:            "[]",
		Sites:              "[]",
	}
	profiles.RecomputeAccount(account)

	if err := db.Create(account).Error; err != nil {
		return nil, err
	}

	// Fetch to get nested structures populated
	db.Preload("Owner").Preload("ParentAccount").First(account, "id = ?", account.ID)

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

func (s *service) UpdateAccount(db *gorm.DB, id string, req CreateAccountRequest) (*AccountDTO, error) {
	if err := validateAccountReq(req); err != nil {
		return nil, err
	}

	account := &models.Account{}
	if err := db.First(account, "id = ?", id).Error; err != nil {
		return nil, err
	}

	var ownerID *uuid.UUID
	if req.OwnerID != nil && *req.OwnerID != "" {
		uid, err := uuid.Parse(*req.OwnerID)
		if err != nil {
			return nil, fmt.Errorf("invalid owner_id: %w", err)
		}
		ownerID = &uid
	}

	var parentAccountID *uuid.UUID
	if req.ParentAccountID != nil && *req.ParentAccountID != "" {
		uid, err := uuid.Parse(*req.ParentAccountID)
		if err != nil {
			return nil, fmt.Errorf("invalid parent_account_id: %w", err)
		}
		parentAccountID = &uid
	}

	if err := validateRefs(db, account.TenantID, ownerID, parentAccountID, &account.ID); err != nil {
		return nil, err
	}

	tagsJSON := "[]"
	if len(req.Tags) > 0 {
		b, err := json.Marshal(req.Tags)
		if err == nil {
			tagsJSON = string(b)
		}
	}

	account.Name = req.Name
	account.LegalName = req.LegalName
	account.RegistrationNumber = req.RegistrationNumber
	account.TaxNumber = req.TaxNumber
	account.Website = req.Website
	account.Industry = req.Industry
	account.SubSector = req.SubSector
	account.EmployeeCount = req.EmployeeCount
	account.AnnualRevenue = req.AnnualRevenue
	if req.LifecycleStage != "" {
		account.LifecycleStage = req.LifecycleStage
	}
	if req.StrategicTier != "" {
		account.StrategicTier = req.StrategicTier
	}
	account.IsStrategicAccount = req.IsStrategicAccount
	account.OwnerID = ownerID
	account.ParentAccountID = parentAccountID
	account.Address = req.Address
	account.District = req.District
	account.Province = req.Province
	account.Country = req.Country
	account.Phone = req.Phone
	account.Email = req.Email
	account.Tags = tagsJSON
	account.Notes = req.Notes
	if req.Status != "" {
		account.Status = req.Status
	}
	profiles.RecomputeAccount(account)

	if err := db.Save(account).Error; err != nil {
		return nil, err
	}

	db.Preload("Owner").Preload("ParentAccount").First(account, "id = ?", account.ID)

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

func (s *service) CreateContact(db *gorm.DB, tenantID string, accountID string, req CreateContactRequest) (*ContactDTO, error) {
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

	seniority := req.Seniority
	if seniority == "" {
		seniority = "STAFF"
	}
	buyingRole := req.BuyingRole
	if buyingRole == "" {
		buyingRole = "USER"
	}
	status := req.Status
	if status == "" {
		status = "ACTIVE"
	}

	contact := &models.Contact{
		TenantID:    tenantID,
		AccountID:   &accUID,
		FirstName:   req.FirstName,
		LastName:    req.LastName,
		JobTitle:    req.JobTitle,
		Department:  req.Department,
		Email:       req.Email,
		Phone:       req.Phone,
		Mobile:      req.Mobile,
		LinkedInURL: req.LinkedInURL,
		Seniority:   seniority,
		BuyingRole:  buyingRole,
		IsPrimary:   req.IsPrimary,
		Notes:       req.Notes,
		Status:      status,
	}

	profiles.RecomputeContact(contact)

	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(contact).Error; err != nil {
			return err
		}
		return profiles.EnsureLinkForContact(tx, tenantID, contact.ID, accUID, contact.JobTitle, contact.Department)
	})
	if err != nil {
		return nil, err
	}

	if req.IsPrimary {
		db.Model(&models.Contact{}).Where("account_id = ? AND id != ?", accUID, contact.ID).Update("is_primary", false)
	}

	db.Preload("Account").First(contact, "id = ?", contact.ID)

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

func (s *service) UpdateContact(db *gorm.DB, id string, req CreateContactRequest) (*ContactDTO, error) {
	if err := validateContactReq(req); err != nil {
		return nil, err
	}

	contact := &models.Contact{}
	if err := db.First(contact, "id = ?", id).Error; err != nil {
		return nil, err
	}

	contact.FirstName = req.FirstName
	contact.LastName = req.LastName
	contact.JobTitle = req.JobTitle
	contact.Department = req.Department
	contact.Email = req.Email
	contact.Phone = req.Phone
	contact.Mobile = req.Mobile
	contact.LinkedInURL = req.LinkedInURL
	if req.Seniority != "" {
		contact.Seniority = req.Seniority
	}
	if req.BuyingRole != "" {
		contact.BuyingRole = req.BuyingRole
	}
	contact.IsPrimary = req.IsPrimary
	contact.Notes = req.Notes
	if req.Status != "" {
		contact.Status = req.Status
	}
	profiles.RecomputeContact(contact)

	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(contact).Error; err != nil {
			return err
		}
		if contact.AccountID != nil {
			return profiles.EnsureLinkForContact(tx, contact.TenantID, contact.ID, *contact.AccountID, contact.JobTitle, contact.Department)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if req.IsPrimary && contact.AccountID != nil {
		db.Model(&models.Contact{}).Where("account_id = ? AND id != ?", *contact.AccountID, contact.ID).Update("is_primary", false)
	}

	db.Preload("Account").First(contact, "id = ?", contact.ID)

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
