package captures_test

import (
	"context"
	"errors"
	"testing"

	"backend/models"
	"backend/modules/captures"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type hookCall struct {
	actor   profiles.Actor
	company uuid.UUID
}

// recordCompanyHook records each call and checks that the session it receives
// works, is not tied to a tenant filter and already sees the saved capture.
func recordCompanyHook(e *env) *[]hookCall {
	calls := &[]hookCall{}
	e.svc.OnCompanyCaptured = func(ctx context.Context, db *gorm.DB, actor profiles.Actor, companyID uuid.UUID) {
		if ctx == nil || ctx.Err() != nil {
			e.t.Error("the hook needs a live context")
		}
		var companies, confirmed int64
		if err := db.Model(&models.Account{}).Where("id = ?", companyID).Count(&companies).Error; err != nil {
			e.t.Errorf("hook session: %v", err)
		}
		if err := db.Model(&models.Capture{}).Where("account_id = ? AND status = ?", companyID, captures.StatusConfirmed).Count(&confirmed).Error; err != nil {
			e.t.Errorf("hook session: %v", err)
		}
		if companies != 1 || confirmed == 0 {
			e.t.Errorf("the hook must run after the commit: companies=%d confirmed captures=%d", companies, confirmed)
		}
		*calls = append(*calls, hookCall{actor: actor, company: companyID})
	}
	return calls
}

func scopedSession(e *env) *gorm.DB {
	return e.db.Where("tenant_id = ?", tenantA).Session(&gorm.Session{NewDB: false})
}

func TestOnCompanyCapturedAfterLeadForm(t *testing.T) {
	e := newEnv(t)
	calls := recordCompanyHook(e)
	in := captures.FormInput{ClientKey: key(), Values: map[string]string{"person_first_name": "Chipo", "person_last_name": "Banda", "company_name": "Zamsolar Ltd"}}

	// the handler passes its tenant-scoped session
	res, err := e.svc.SubmitForm(scopedSession(e), e.sales, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || res.CompanyID == nil || (*calls)[0].company != *res.CompanyID {
		t.Fatalf("calls %+v result %+v", *calls, res)
	}
	if got := (*calls)[0].actor; got.UserID != e.sales.UserID || got.TenantID != tenantA || got.User == nil {
		t.Fatalf("actor: %+v", got)
	}

	// the same request again only returns the stored result
	again, err := e.svc.SubmitForm(e.db, e.sales, in)
	if err != nil || !again.AlreadyConfirmed {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	if len(*calls) != 1 {
		t.Fatalf("a repeated request must not call the hook: %d", len(*calls))
	}

	// a lead with no company
	if _, err := e.svc.SubmitForm(e.db, e.sales, captures.FormInput{ClientKey: key(),
		Values: map[string]string{"person_first_name": "Mutale", "person_last_name": "Phiri"}}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("no company, no call: %d", len(*calls))
	}

	// a lead that is not saved because a choice is needed
	var decision *captures.DecisionRequired
	_, err = e.svc.SubmitForm(e.db, e.sales, captures.FormInput{ClientKey: key(), Values: map[string]string{"company_name": "Zamsolar Limited"}})
	if !errors.As(err, &decision) {
		t.Fatalf("want a decision request, got %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("nothing saved, no call: %d", len(*calls))
	}

	// linking a lead to a company already recorded is a capture with that company
	linked, err := e.svc.SubmitForm(e.db, e.sales, captures.FormInput{ClientKey: key(), Values: map[string]string{"need": "10 panels"},
		Company: captures.EntityChoice{Action: "link", ID: res.CompanyID.String(), Pick: true}})
	if err != nil {
		t.Fatal(err)
	}
	if linked.CompanyOutcome != "LINKED" || len(*calls) != 2 || (*calls)[1].company != *res.CompanyID {
		t.Fatalf("linked: %+v calls %+v", linked, *calls)
	}
}

func TestOnCompanyCapturedAfterConfirm(t *testing.T) {
	e := newEnv(t)
	calls := recordCompanyHook(e)
	c := e.card(e.sales)
	draft := e.acceptAll(e.sales, c)
	if len(*calls) != 0 {
		t.Fatal("reading a capture must not call the hook")
	}
	res, err := e.svc.Confirm(scopedSession(e), e.sales, c.ID, draft)
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || res.CompanyID == nil || (*calls)[0].company != *res.CompanyID {
		t.Fatalf("calls %+v result %+v", *calls, res)
	}
	again, err := e.svc.Confirm(e.db, e.sales, c.ID, draft)
	if err != nil || !again.AlreadyConfirmed {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	if len(*calls) != 1 {
		t.Fatalf("a second confirm must not call the hook: %d", len(*calls))
	}
}

func TestOnCompanyCapturedPanicDoesNotFailTheCapture(t *testing.T) {
	e := newEnv(t)
	called := 0
	e.svc.OnCompanyCaptured = func(context.Context, *gorm.DB, profiles.Actor, uuid.UUID) {
		called++
		panic("research is broken")
	}
	res, err := e.svc.SubmitForm(e.db, e.sales, captures.FormInput{ClientKey: key(), Values: map[string]string{"company_name": "Zamsolar Ltd"}})
	if err != nil || res == nil || res.CompanyID == nil {
		t.Fatalf("form: %+v %v", res, err)
	}
	c := e.card(e.sales)
	res, err = e.svc.Confirm(e.db, e.sales, c.ID, e.acceptAll(e.sales, c))
	if err != nil || res == nil || res.CompanyID == nil {
		t.Fatalf("confirm: %+v %v", res, err)
	}
	if called != 2 {
		t.Fatalf("calls: %d", called)
	}
	if got := e.reload(c).Status; got != captures.StatusConfirmed {
		t.Fatalf("status: %s", got)
	}
}
