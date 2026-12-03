package db

import (
	"errors"
	"testing"

	"backend/internal/testdb"
	"backend/models"

	"gorm.io/gorm"
)

// The tenant-scoped handle the middleware gives every request filters reads by
// tenant. It must also stamp creates with the tenant, and refuse a row that names
// another one, so no handler can save data without a tenant or into someone else's.
func TestScopedCreatesAreStampedWithTheTenant(t *testing.T) {
	base := testdb.NewBase(t)
	if err := RegisterTenantCallbacks(base); err != nil {
		t.Fatal(err)
	}
	scoped := ScopeToTenant(base, "tenant-a")
	tenantOf := func(code string) string {
		var d models.Department
		base.Where("code = ?", code).First(&d)
		return d.TenantID
	}

	// an empty tenant is filled in
	if err := scoped.Create(&models.Department{Name: "Sales", Code: "SAL"}).Error; err != nil {
		t.Fatal(err)
	}
	if got := tenantOf("SAL"); got != "tenant-a" {
		t.Errorf("stamped tenant = %q", got)
	}

	// a row naming another tenant is refused and not saved
	err := scoped.Create(&models.Department{Name: "Finance", Code: "FIN", TenantID: "tenant-b"}).Error
	if !errors.Is(err, ErrCrossTenantCreate) {
		t.Errorf("cross-tenant create: %v", err)
	}
	if got := tenantOf("FIN"); got != "" {
		t.Errorf("the refused row was saved in %q", got)
	}

	// the same tenant, set explicitly, is fine
	if err := scoped.Create(&models.Department{Name: "Legal", Code: "LEG", TenantID: "tenant-a"}).Error; err != nil {
		t.Errorf("explicit same tenant: %v", err)
	}

	// batches and creates inside a transaction are stamped too
	batch := []models.Department{{Name: "Ops", Code: "OPS"}, {Name: "IT", Code: "IT"}}
	if err := scoped.Create(&batch).Error; err != nil {
		t.Fatal(err)
	}
	if err := scoped.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&models.Department{Name: "Audit", Code: "AUD"}).Error
	}); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"OPS", "IT", "AUD"} {
		if got := tenantOf(code); got != "tenant-a" {
			t.Errorf("%s stamped %q", code, got)
		}
	}

	// reads stay scoped, and an unscoped handle is left alone
	if err := base.Create(&models.Department{Name: "Other", Code: "OTH", TenantID: "tenant-b"}).Error; err != nil {
		t.Fatalf("unscoped create with its own tenant: %v", err)
	}
	var n int64
	scoped.Model(&models.Department{}).Count(&n)
	if n != 5 { // SAL, LEG, OPS, IT, AUD (FIN was refused)
		t.Errorf("tenant-a sees %d departments, want 5", n)
	}
}
