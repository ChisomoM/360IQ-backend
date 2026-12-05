package departments_test

import (
	"testing"
	"time"

	"backend/db"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/departments"
	"backend/modules/hr"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// The module migrations run after the core migration in production. They must
// be idempotent there and leave a schema the modules work on.
func TestMigrationsOnProductionSchema(t *testing.T) {
	gdb := testdb.OpenProduction(t)
	if err := db.MigrateDB(gdb, zap.NewNop().Sugar()); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := departments.Migrate(gdb); err != nil {
			t.Fatalf("departments.Migrate run %d: %v", i+1, err)
		}
		if err := hr.Migrate(gdb); err != nil {
			t.Fatalf("hr.Migrate run %d: %v", i+1, err)
		}
	}

	tenant := uuid.NewString()
	u := models.User{TenantID: tenant, Email: "a@example.com", PasswordHash: "x", RoleSlug: "user", FirstName: "Ada"}
	if err := gdb.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	dept, err := departments.CreateDepartment(gdb, tenant, departments.DepartmentInput{Name: "Registry", Code: "REG"})
	if err != nil {
		t.Fatal(err)
	}
	for step, fn := range []func() error{
		func() error { return departments.AssignUsers(gdb, tenant, dept.ID, []uuid.UUID{u.ID}) },
		func() error { return departments.SetPermissions(gdb, tenant, dept.ID, u.ID, []string{"documents.read"}) },
		func() error { return departments.SetPermissions(gdb, tenant, dept.ID, u.ID, []string{"documents.read"}) },
		func() error { return departments.RemoveUser(gdb, tenant, dept.ID, u.ID) },
		func() error { return departments.AssignUsers(gdb, tenant, dept.ID, []uuid.UUID{u.ID}) },
	} {
		if err := fn(); err != nil {
			t.Fatalf("step %d: %v", step+1, err)
		}
	}
	users, total, err := departments.GetDepartmentUsers(gdb, tenant, dept.ID, departments.Page{})
	if err != nil || total != 1 || len(users) != 1 {
		t.Fatalf("members: %d %d %v", total, len(users), err)
	}

	a := hr.Actor{TenantID: tenant, UserID: u.ID}
	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	if _, err := hr.CreateLeaveRequest(gdb, a, hr.LeaveInput{LeaveType: "annual", StartDate: day, EndDate: day}); err != nil {
		t.Fatal(err)
	}
	if _, err := hr.SubmitApplication(gdb, tenant, hr.ApplicationInput{FirstName: "B", LastName: "C", Email: "b@example.com"}); err != nil {
		t.Fatal(err)
	}
	if l, err := hr.ListApplications(gdb, tenant, ""); err != nil || len(l) != 1 {
		t.Fatalf("applications: %d %v", len(l), err)
	}
}
