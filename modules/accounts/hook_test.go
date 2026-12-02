package accounts_test

import (
	"context"
	"net/http"
	"testing"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestOnCompanyCreatedOnlyForAReallyCreatedCompany(t *testing.T) {
	e := setup(t)
	var calls []uuid.UUID
	e.h.SetOnCompanyCreated(func(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) {
		if ctx == nil || actor.UserID != e.admin.ID || actor.TenantID != tenant || actor.User == nil {
			t.Errorf("actor: %+v", actor)
		}
		// the session is usable and the company is already saved
		var n int64
		if err := db.Model(&models.Account{}).Where("tenant_id = ? AND id = ?", tenant, companyID).Count(&n).Error; err != nil || n != 1 {
			t.Errorf("hook session: n=%d err=%v", n, err)
		}
		calls = append(calls, companyID)
	})

	const body = `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com"}`
	code, out := e.call(t, e.h.CreateAccount, "POST", "", body, e.admin)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, out)
	}
	id := data(t, out)["id"].(string)
	if len(calls) != 1 || calls[0].String() != id {
		t.Fatalf("calls: %v, company %s", calls, id)
	}

	// the same website links to the company already recorded
	code, out = e.call(t, e.h.CreateAccount, "POST", "", body, e.admin)
	if code != http.StatusCreated || data(t, out)["linked_existing"] != true {
		t.Fatalf("linked: %d %s", code, out)
	}
	// a similar name needs a decision: nothing is created
	code, out = e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Mukuba Copper","tax_number":"T-1"}`, e.admin)
	if code != http.StatusConflict {
		t.Fatalf("possible duplicate: %d %s", code, out)
	}
	// a request that is refused
	code, out = e.call(t, e.h.CreateAccount, "POST", "", `{"name":"No identifier Ltd"}`, e.admin)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid: %d %s", code, out)
	}
	if len(calls) != 1 {
		t.Fatalf("only the created company counts: %v", calls)
	}
}

func TestOnCompanyCreatedPanicDoesNotFailTheRequest(t *testing.T) {
	e := setup(t)
	called := 0
	e.h.SetOnCompanyCreated(func(context.Context, *gorm.DB, profiles.Actor, uuid.UUID) {
		called++
		panic("research is broken")
	})
	code, out := e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com"}`, e.admin)
	if code != http.StatusCreated || called != 1 || data(t, out)["id"] == "" {
		t.Fatalf("create: %d called=%d %s", code, called, out)
	}
}
