package db

import (
	"errors"
	"reflect"

	"gorm.io/gorm"
)

// tenantSetting is the gorm setting that carries the request's tenant on a
// tenant-scoped handle, so the create callback can see it.
const tenantSetting = "360iq:tenant_id"

// ErrCrossTenantCreate refuses a create through a tenant-scoped handle for a
// row that names a different tenant.
var ErrCrossTenantCreate = errors.New("a record cannot be created in another tenant")

// ScopeToTenant returns a handle whose reads are filtered to the tenant and
// whose creates are stamped with it: a model with an empty TenantID gets the
// tenant, and one that names another tenant is refused. The tenant middleware
// hands this handle to every request.
func ScopeToTenant(d *gorm.DB, tenantID string) *gorm.DB {
	return d.Set(tenantSetting, tenantID).Where("tenant_id = ?", tenantID).Session(&gorm.Session{NewDB: false})
}

// RegisterTenantCallbacks installs the create callback behind ScopeToTenant.
// Call it once on each connection that serves requests.
func RegisterTenantCallbacks(d *gorm.DB) error {
	return d.Callback().Create().Before("gorm:create").Register("360iq:tenant_on_create", stampTenant)
}

func stampTenant(tx *gorm.DB) {
	v, ok := tx.Get(tenantSetting)
	if !ok {
		return // not a tenant-scoped handle: migrations, seeds, background work
	}
	tenant, _ := v.(string)
	if tenant == "" || tx.Statement.Schema == nil {
		return
	}
	field := tx.Statement.Schema.LookUpField("TenantID")
	if field == nil || field.FieldType.Kind() != reflect.String {
		return // a model without a tenant column
	}
	ctx := tx.Statement.Context
	stamp := func(rv reflect.Value) {
		cur, zero := field.ValueOf(ctx, rv)
		if zero {
			if err := field.Set(ctx, rv, tenant); err != nil {
				tx.AddError(err)
			}
			return
		}
		if s, _ := cur.(string); s != tenant {
			tx.AddError(ErrCrossTenantCreate)
		}
	}
	rv := tx.Statement.ReflectValue
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			stamp(reflect.Indirect(rv.Index(i)))
		}
	case reflect.Struct:
		stamp(rv)
	}
}
