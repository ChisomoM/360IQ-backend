package db

import (
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"

	"go.uber.org/zap"
)

// M13: a database where onboarding_requests already exists is backfilled once,
// and only for tenants created before the earliest request.
func TestOnboardingBackfillOnceWithCutoff(t *testing.T) {
	gdb := testdb.Open(t)
	if err := gdb.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Role{}, &models.Department{}, &models.OnboardingRequest{}); err != nil {
		t.Skip("cannot build schema: " + err.Error())
	}
	now := time.Now()
	old := models.Tenant{Name: "OldCo", Config: "{}", Features: "{}"}
	newer := models.Tenant{Name: "NewCo", Config: "{}", Features: "{}"}
	later := models.Tenant{Name: "LaterCo", Config: "{}", Features: "{}"}
	for _, tn := range []*models.Tenant{&old, &newer, &later} {
		if err := gdb.Create(tn).Error; err != nil {
			t.Skip("tenant create: " + err.Error())
		}
	}
	gdb.Model(&models.Tenant{}).Where("id = ?", old.ID).Update("created_at", now.Add(-72*time.Hour))
	gdb.Model(&models.Tenant{}).Where("id = ?", newer.ID).Update("created_at", now.Add(-24*time.Hour))
	gdb.Model(&models.Tenant{}).Where("id = ?", later.ID).Update("created_at", now.Add(-1*time.Hour))
	// onboarding launched 48h ago; NewCo's request is the earliest
	req := models.OnboardingRequest{TenantID: newer.ID.String(), CompanyName: "NewCo", State: "PENDING"}
	if err := gdb.Create(&req).Error; err != nil {
		t.Skip("request create: " + err.Error())
	}
	gdb.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", newer.ID.String()).Update("created_at", now.Add(-48*time.Hour))

	log := zap.NewNop().Sugar()
	if err := migrateOnboardingRequests(gdb, log); err != nil {
		t.Fatal(err)
	}
	state := func(id string) string {
		var r models.OnboardingRequest
		if gdb.Where("tenant_id = ?", id).First(&r).Error != nil {
			return "NONE"
		}
		return r.State
	}
	if state(old.ID.String()) != "ACTIVE" {
		t.Errorf("a tenant older than onboarding is onboarded: %s", state(old.ID.String()))
	}
	if state(newer.ID.String()) != "PENDING" {
		t.Errorf("an existing request is never modified: %s", state(newer.ID.String()))
	}
	if state(later.ID.String()) != "NONE" {
		t.Errorf("a tenant created after onboarding launched must not be auto-approved: %s", state(later.ID.String()))
	}
	// second start: nothing more happens, even for a new tenant without a record
	late2 := models.Tenant{Name: "Late2", Config: "{}", Features: "{}"}
	gdb.Create(&late2)
	if err := migrateOnboardingRequests(gdb, log); err != nil {
		t.Fatal(err)
	}
	if state(late2.ID.String()) != "NONE" {
		t.Error("the backfill must run only once")
	}
}
