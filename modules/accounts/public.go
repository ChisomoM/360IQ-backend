package accounts

import (
	"context"

	"backend/global"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service defines the public interface for Accounts, Contacts, and Business Units operations.
type Service interface {
	CreateAccount(db *gorm.DB, actor profiles.Actor, tenantID string, req CreateAccountRequest) (*AccountDTO, error)
	GetAccount(db *gorm.DB, id string) (*AccountDTO, error)
	ListAccounts(db *gorm.DB, search, lifecycleStage, industry, ownerID string, page, pageSize int, searchSensitive bool) ([]*AccountDTO, int64, error)
	UpdateAccount(db *gorm.DB, actor profiles.Actor, id string, req CreateAccountRequest) (*AccountDTO, error)
	DeleteAccount(db *gorm.DB, id string) error

	CreateContact(db *gorm.DB, actor profiles.Actor, tenantID string, accountID string, req CreateContactRequest) (*ContactDTO, error)
	ListContacts(db *gorm.DB, accountID string) ([]*ContactDTO, error)
	UpdateContact(db *gorm.DB, actor profiles.Actor, id string, req CreateContactRequest) (*ContactDTO, error)
	DeleteContact(db *gorm.DB, id string) error

	CreateBusinessUnit(db *gorm.DB, tenantID string, accountID string, req CreateBusinessUnitRequest) (*BusinessUnitDTO, error)
	ListBusinessUnits(db *gorm.DB, accountID string) ([]*BusinessUnitDTO, error)
	UpdateBusinessUnit(db *gorm.DB, id string, req CreateBusinessUnitRequest) (*BusinessUnitDTO, error)
	DeleteBusinessUnit(db *gorm.DB, id string) error
}

// CompanyCreatedHook is told about a company the accounts API has created. It
// has the same signature as profiles.Handler.OnCompanyCreated.
type CompanyCreatedHook = func(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID)

// Handler defines the public HTTP entry points.
type Handler interface {
	// SetOnCompanyCreated sets the hook CreateAccount calls after it really
	// created a company (not when it matched an existing one or found possible
	// duplicates). db is a clean session. The hook must return quickly; a panic
	// in it is recovered so the create request still succeeds. Set it before
	// serving requests; nil switches it off.
	SetOnCompanyCreated(hook CompanyCreatedHook)

	CreateAccount(c echo.Context) error
	GetAccount(c echo.Context) error
	ListAccounts(c echo.Context) error
	UpdateAccount(c echo.Context) error
	DeleteAccount(c echo.Context) error

	CreateContact(c echo.Context) error
	ListContacts(c echo.Context) error
	UpdateContact(c echo.Context) error
	DeleteContact(c echo.Context) error

	CreateBusinessUnit(c echo.Context) error
	ListBusinessUnits(c echo.Context) error
	UpdateBusinessUnit(c echo.Context) error
	DeleteBusinessUnit(c echo.Context) error
}

// NewService instantiates a new account service.
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler instantiates a new account HTTP handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
