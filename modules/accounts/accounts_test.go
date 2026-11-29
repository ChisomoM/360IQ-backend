package accounts_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/accounts"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const tenant = "tenant-a"

type env struct {
	db      *gorm.DB
	h       accounts.Handler
	admin   models.User
	limited models.User
}

func setup(t *testing.T) *env {
	t.Helper()
	db := testdb.New(t)
	if err := profiles.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	return &env{
		db: db, h: accounts.NewHandler(accounts.NewService(nil)),
		admin: testdb.User(t, db, tenant, "super_admin"), limited: testdb.User(t, db, tenant, "user"),
	}
}

// call runs a handler the way the router does: tenant-scoped session, authenticated user.
func (e *env) call(t *testing.T, h func(echo.Context) error, method, query, body string, user models.User, params ...string) (int, string) {
	t.Helper()
	ec := echo.New()
	req := httptest.NewRequest(method, "/x"+query, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := ec.NewContext(req, rec)
	if len(params) > 0 {
		c.SetParamNames("id")
		c.SetParamValues(params[0])
	}
	c.Set("tenantID", tenant)
	c.Set("db", e.db.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false}))
	u := user
	c.Set("user", &u)
	c.Set("user_id", user.ID.String())
	if err := h(c); err != nil {
		t.Fatalf("handler error: %v", err)
	}
	return rec.Code, rec.Body.String()
}

func data(t *testing.T, body string) map[string]interface{} {
	t.Helper()
	var r struct{ Data map[string]interface{} }
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("bad json %s: %v", body, err)
	}
	return r.Data
}

func (e *env) makeAccountAndContact(t *testing.T) (accountID, contactID string) {
	t.Helper()
	code, body := e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com","phone":"0977999888","email":"ops@mukuba.example.com","notes":"SECRETACCOUNTNOTE","tax_number":"TPIN-SECRET"}`, e.admin)
	if code != http.StatusCreated {
		t.Fatalf("create account: %d %s", code, body)
	}
	accountID = data(t, body)["id"].(string)
	code, body = e.call(t, e.h.CreateContact, "POST", "", `{"first_name":"Bwalya","last_name":"Mwansa","job_title":"Head of Procurement","email":"bwalya.private@mukuba.example.com","phone":"0977123456","notes":"SECRETCONTACTNOTE","buying_role":"PROCUREMENT"}`, e.admin, accountID)
	if code != http.StatusCreated {
		t.Fatalf("create contact: %d %s", code, body)
	}
	return accountID, data(t, body)["id"].(string)
}

func TestOldEndpointsMaskSensitiveValues(t *testing.T) {
	e := setup(t)
	accountID, _ := e.makeAccountAndContact(t)
	secrets := []string{"bwalya.private", "123456", "SECRET", "999888", "ops@mukuba", "TPIN"}

	check := func(name, body string, wantLeak bool) {
		t.Helper()
		leaked := false
		for _, s := range secrets {
			if strings.Contains(body, s) {
				leaked = true
			}
		}
		if leaked != wantLeak {
			t.Errorf("%s: leak=%v want=%v: %s", name, leaked, wantLeak, body)
		}
	}
	for _, c := range []struct {
		name string
		user models.User
		leak bool
	}{{"admin", e.admin, true}, {"limited", e.limited, false}} {
		_, body := e.call(t, e.h.GetAccount, "GET", "", "", c.user, accountID)
		check(c.name+" GetAccount", body, c.leak)
		_, body = e.call(t, e.h.ListAccounts, "GET", "", "", c.user)
		check(c.name+" ListAccounts", body, c.leak)
		_, body = e.call(t, e.h.ListContacts, "GET", "", "", c.user, accountID)
		check(c.name+" ListContacts", body, c.leak)
		if !strings.Contains(body, "Bwalya") || !strings.Contains(body, "Head of Procurement") {
			t.Errorf("%s: names and titles stay visible: %s", c.name, body)
		}
		if !strings.Contains(body, "PROCUREMENT") {
			t.Errorf("%s: the new buying role is accepted and returned: %s", c.name, body)
		}
	}
	// update responses are masked too
	_, body := e.call(t, e.h.UpdateAccount, "PUT", "", `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com"}`, e.limited, accountID)
	check("limited UpdateAccount response", body, false)

	// search cannot probe masked values
	_, body = e.call(t, e.h.ListAccounts, "GET", "?search=ops@mukuba", "", e.limited)
	if data(t, body)["total"].(float64) != 0 {
		t.Errorf("a limited user must not find an account by its hidden email: %s", body)
	}
	_, body = e.call(t, e.h.ListAccounts, "GET", "?search=ops@mukuba", "", e.admin)
	if data(t, body)["total"].(float64) != 1 {
		t.Errorf("an admin can search by email: %s", body)
	}
}

func TestOldEndpointsNeverSaveMaskedValuesBack(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)

	// what a limited user's edit form would send back
	_, body := e.call(t, e.h.ListContacts, "GET", "", "", e.limited, accountID)
	var list struct{ Data []map[string]interface{} }
	_ = json.Unmarshal([]byte(body), &list)
	c := list.Data[0]
	payload, _ := json.Marshal(map[string]interface{}{
		"first_name": c["first_name"], "last_name": c["last_name"], "job_title": "Procurement Lead",
		"email": c["email"], "phone": c["phone"], "mobile": c["mobile"], "notes": c["notes"], "linkedin_url": c["linkedin_url"],
	})
	code, body := e.call(t, e.h.UpdateContact, "PUT", "", string(payload), e.limited, contactID)
	if code != http.StatusOK {
		t.Fatalf("update: %d %s", code, body)
	}
	var stored models.Contact
	e.db.First(&stored, "id = ?", contactID)
	if stored.Email != "bwalya.private@mukuba.example.com" || stored.Phone != "0977123456" || stored.Notes != "SECRETCONTACTNOTE" {
		t.Fatalf("masked values must not overwrite stored ones: %+v", stored)
	}
	if stored.JobTitle != "Procurement Lead" {
		t.Fatalf("the real edit is saved: %q", stored.JobTitle)
	}
	// blanks from a user who cannot see the field also keep the stored value
	code, _ = e.call(t, e.h.UpdateContact, "PUT", "", `{"first_name":"Bwalya","last_name":"Mwansa","email":"","phone":"","notes":""}`, e.limited, contactID)
	if code != http.StatusOK {
		t.Fatalf("update with blanks: %d", code)
	}
	e.db.First(&stored, "id = ?", contactID)
	if stored.Email == "" || stored.Phone == "" || stored.Notes == "" {
		t.Fatalf("blanks from a masked viewer must not erase data: %+v", stored)
	}
	// writing a masked placeholder through create is refused
	code, _ = e.call(t, e.h.CreateContact, "POST", "", `{"first_name":"X","email":"a•••@b•••.com"}`, e.limited, accountID)
	if code != http.StatusBadRequest {
		t.Fatalf("create with a masked value must be refused, got %d", code)
	}

	// account
	body2 := `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com","phone":"••••••••88","email":"o•••@m•••.com","notes":"••••••••","tax_number":"••••••••","industry":"Mining"}`
	code, b := e.call(t, e.h.UpdateAccount, "PUT", "", body2, e.limited, accountID)
	if code != http.StatusOK {
		t.Fatalf("update account: %d %s", code, b)
	}
	var acc models.Account
	e.db.First(&acc, "id = ?", accountID)
	if acc.Phone != "0977999888" || acc.Email != "ops@mukuba.example.com" || acc.Notes != "SECRETACCOUNTNOTE" || acc.TaxNumber != "TPIN-SECRET" || acc.Industry != "Mining" {
		t.Fatalf("account: %+v", acc)
	}
}

func TestDeletingAnAccountKeepsPeopleAndHistory(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)
	cid := uuid.MustParse(contactID)
	actor := profiles.Actor{UserID: e.admin.ID, TenantID: tenant, CanSeeSensitive: true, User: &e.admin}
	if _, err := profiles.AddInteraction(e.db, actor, profiles.InteractionInput{ContactID: &cid, Kind: "NOTE", Summary: "kept"}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, e.db, &models.PersonCompanyLink{}, "contact_id = ?", cid); n != 1 {
		t.Fatalf("the old create endpoint must also create the link, got %d", n)
	}

	code, _ := e.call(t, e.h.DeleteAccount, "DELETE", "", "", e.admin, accountID)
	if code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	var c models.Contact
	if err := e.db.First(&c, "id = ?", contactID).Error; err != nil {
		t.Fatalf("the person must survive: %v", err)
	}
	if c.AccountID != nil {
		t.Fatalf("primary pointer is cleared: %v", c.AccountID)
	}
	if n := countRows(t, e.db, &models.PersonCompanyLink{}, "contact_id = ?", cid); n != 1 {
		t.Fatal("link history is kept")
	}
	if n := countRows(t, e.db, &models.PersonCompanyLink{}, "contact_id = ? AND end_date IS NULL", cid); n != 0 {
		t.Fatal("M15: a deleted company must have its links ended")
	}
	if n := countRows(t, e.db, &models.ProfileInteraction{}, "contact_id = ? AND kind = 'NOTE'", cid); n != 1 {
		t.Fatal("timeline is kept")
	}
	p, err := profiles.ListPeople(e.db, actor, profiles.PersonFilter{})
	if err != nil || p.Total != 1 {
		t.Fatalf("person still listed: %v %+v", err, p)
	}
}

func TestContactsAreListedThroughLinksNotOnlyThePrimaryPointer(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)
	actor := profiles.Actor{UserID: e.admin.ID, TenantID: tenant, CanSeeSensitive: true, User: &e.admin}
	res, err := profiles.CreateCompany(e.db, actor, profiles.CompanyInput{Name: "Second Co Ltd"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.AddLink(e.db, actor, profiles.LinkInput{ContactID: uuid.MustParse(contactID), AccountID: res.ID, Title: "Adviser"}); err != nil {
		t.Fatal(err)
	}
	_, body := e.call(t, e.h.ListContacts, "GET", "", "", e.admin, res.ID.String())
	var list struct{ Data []map[string]interface{} }
	_ = json.Unmarshal([]byte(body), &list)
	if len(list.Data) != 1 || list.Data[0]["account_id"] != res.ID.String() || list.Data[0]["account_name"] != "Second Co Ltd" {
		t.Fatalf("the person works at both companies and is shown for the one being listed: %s", body)
	}
	_, body = e.call(t, e.h.GetAccount, "GET", "", "", e.admin, accountID)
	if !strings.Contains(body, "Bwalya") {
		t.Fatalf("still listed at the first company: %s", body)
	}
}

func countRows(t *testing.T, db *gorm.DB, model interface{}, where string, args ...interface{}) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// H4: another tenant's user or company cannot be set as owner or parent.
func TestAccountOwnerAndParentMustBelongToTenant(t *testing.T) {
	e := setup(t)
	foreignUser := testdb.User(t, e.db, "tenant-b", "user")
	foreign := models.Account{TenantID: "tenant-b", Name: "Foreign Co", Status: "ACTIVE", Aliases: "[]", Sites: "[]", Tags: "[]"}
	foreign.ID = uuid.New()
	if err := e.db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	for name, payload := range map[string]string{
		"owner":  `{"name":"Mine","owner_id":"` + foreignUser.ID.String() + `"}`,
		"parent": `{"name":"Mine","parent_account_id":"` + foreign.ID.String() + `"}`,
	} {
		code, body := e.call(t, e.h.CreateAccount, "POST", "", payload, e.admin)
		if code < 400 || strings.Contains(body, "Foreign Co") {
			t.Errorf("%s: want a refusal that leaks nothing, got %d %s", name, code, body)
		}
	}
	var n int64
	e.db.Model(&models.Account{}).Where("tenant_id = ? AND name = ?", tenant, "Mine").Count(&n)
	if n != 0 {
		t.Error("nothing may be created")
	}
}

// H3: the old write endpoints use matching, provenance and audit.
func TestOldWritesGoThroughProfilesMatchingProvenanceAndAudit(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)

	var prov, aud int64
	e.db.Model(&models.ProfileFieldValue{}).Where("entity_id = ? AND field = 'phone'", accountID).Count(&prov)
	e.db.Model(&models.AuditLog{}).Where("resource_id = ?", accountID).Count(&aud)
	if prov == 0 || aud == 0 {
		t.Errorf("company create needs provenance (%d) and audit (%d)", prov, aud)
	}
	e.db.Model(&models.ProfileFieldValue{}).Where("entity_id = ? AND field = 'title'", contactID).Count(&prov)
	if prov == 0 {
		t.Error("person create needs title provenance")
	}

	// a company that looks like an existing one is a 409 the screens can confirm
	code, body := e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Mukuba Copper Limited","registration_number":"RC-2"}`, e.admin)
	if code != http.StatusConflict || !strings.Contains(body, "POSSIBLE_DUPLICATES") {
		t.Fatalf("a similar company must be a 409 with the matches: %d %s", code, body)
	}
	if code, body = e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Mukuba Copper Limited","registration_number":"RC-2","confirm_create":true}`, e.admin); code != http.StatusCreated {
		t.Fatalf("create anyway: %d %s", code, body)
	}
	// the same for a person
	code, body = e.call(t, e.h.CreateContact, "POST", "", `{"first_name":"Bwalya","last_name":"Mwansa","email":"someone.else@example.com"}`, e.admin, accountID)
	if code != http.StatusConflict || !strings.Contains(body, "decision_required") {
		t.Fatalf("a similar person must be a 409: %d %s", code, body)
	}
	// an edit is recorded with provenance and an audit entry
	if code, body = e.call(t, e.h.UpdateContact, "PUT", "", `{"first_name":"Bwalya","last_name":"Mwansa","job_title":"Director","email":"bwalya.private@mukuba.example.com"}`, e.admin, contactID); code != http.StatusOK {
		t.Fatalf("update: %d %s", code, body)
	}
	var cur models.ProfileFieldValue
	if err := e.db.Where("entity_id = ? AND field = 'title' AND is_current", contactID).First(&cur).Error; err != nil || cur.Value != "Director" {
		t.Errorf("the edit needs a current provenance row: %+v %v", cur, err)
	}
	var edits int64
	e.db.Model(&models.AuditLog{}).Where("resource_id = ? AND action = 'PROFILE_PERSON_UPDATE'", contactID).Count(&edits)
	if edits == 0 {
		t.Error("the edit must be audited")
	}
}

// N9: the tracked and untracked columns are written in one transaction.
func TestCreateAccountWithOverflowingRevenueLeavesNoCompany(t *testing.T) {
	e := setup(t)
	code, body := e.call(t, e.h.CreateAccount, "POST", "", `{"name":"Overflow Ltd","website":"https://overflow.example.com","annual_revenue":1e20}`, e.admin)
	if code < 400 {
		t.Fatalf("an out-of-range revenue must be refused, got %d %s", code, body)
	}
	if n := countRows(t, e.db, &models.Account{}, "name = ?", "Overflow Ltd"); n != 0 {
		t.Fatalf("a failed create must leave no company, found %d", n)
	}
	if n := countRows(t, e.db, &models.ProfileFieldValue{}, "value = ?", "Overflow Ltd"); n != 0 {
		t.Fatalf("nor provenance rows, found %d", n)
	}
}

func TestUpdateAccountFailureKeepsTrackedColumns(t *testing.T) {
	e := setup(t)
	accountID, _ := e.makeAccountAndContact(t)
	code, _ := e.call(t, e.h.UpdateAccount, "PUT", "", `{"name":"Renamed Ltd","website":"https://mukuba.example.com","annual_revenue":1e20}`, e.admin, accountID)
	if code < 400 {
		t.Fatalf("want a refusal, got %d", code)
	}
	var acc models.Account
	e.db.First(&acc, "id = ?", accountID)
	if acc.Name != "Mukuba Copper Ltd" {
		t.Fatalf("the rename must be rolled back with the failed revenue: %q", acc.Name)
	}
}

func TestCreateContactWithBadMobileLeavesNoPerson(t *testing.T) {
	e := setup(t)
	accountID, _ := e.makeAccountAndContact(t)
	code, body := e.call(t, e.h.CreateContact, "POST", "", `{"first_name":"Chanda","last_name":"Zulu","email":"chanda@mukuba.example.com","mobile":"tbc"}`, e.admin, accountID)
	if code < 400 {
		t.Fatalf("a mobile that is not a number is refused: %d %s", code, body)
	}
	if n := countRows(t, e.db, &models.Contact{}, "first_name = ?", "Chanda"); n != 0 {
		t.Fatalf("no person may be left behind, found %d", n)
	}
}

func TestUnchangedJunkValueDoesNotBlockAnEdit(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)
	e.db.Model(&models.Contact{}).Where("id = ?", contactID).Updates(map[string]interface{}{"mobile": "tbc", "phone": "n/a"})
	e.db.Model(&models.Account{}).Where("id = ?", accountID).Updates(map[string]interface{}{"phone": "tbc"})

	code, body := e.call(t, e.h.UpdateContact, "PUT", "", `{"first_name":"Bwalya","last_name":"Mwansa","job_title":"Director","email":"bwalya.private@mukuba.example.com","phone":"n/a","mobile":"tbc"}`, e.admin, contactID)
	if code != http.StatusOK {
		t.Fatalf("an unchanged junk mobile/phone must not block the edit: %d %s", code, body)
	}
	var c models.Contact
	e.db.First(&c, "id = ?", contactID)
	if c.JobTitle != "Director" || c.Mobile != "tbc" {
		t.Fatalf("title saved, junk left as it was: %+v", c)
	}
	code, body = e.call(t, e.h.UpdateAccount, "PUT", "", `{"name":"Mukuba Copper Ltd","website":"https://mukuba.example.com","phone":"tbc","industry":"Mining"}`, e.admin, accountID)
	if code != http.StatusOK {
		t.Fatalf("account with an unchanged junk phone: %d %s", code, body)
	}
	// a changed junk value is still refused
	code, _ = e.call(t, e.h.UpdateContact, "PUT", "", `{"first_name":"Bwalya","last_name":"Mwansa","email":"bwalya.private@mukuba.example.com","mobile":"call me"}`, e.admin, contactID)
	if code < 400 {
		t.Fatalf("a new junk mobile is refused, got %d", code)
	}
}

func TestStrongMatchOnCreateSaysSoAndKeepsTheExtraValues(t *testing.T) {
	e := setup(t)
	accountID, _ := e.makeAccountAndContact(t)
	// the existing company already has an owner; the create names someone else
	e.db.Model(&models.Account{}).Where("id = ?", accountID).Update("owner_id", e.admin.ID)
	owner := e.limited
	payload := `{"name":"Mukuba Copper","website":"https://mukuba.example.com","strategic_tier":"GOLD","status":"INACTIVE","annual_revenue":5000000,"employee_count":120,"sub_sector":"Smelting","tags":["vip"],"owner_id":"` + owner.ID.String() + `"}`
	code, body := e.call(t, e.h.CreateAccount, "POST", "", payload, e.admin)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("linked: %d %s", code, body)
	}
	d := data(t, body)
	if d["id"] != accountID || d["linked_existing"] != true {
		t.Fatalf("the answer must say it linked to the existing company: %s", body)
	}
	var acc models.Account
	e.db.First(&acc, "id = ?", accountID)
	if acc.AnnualRevenue != 5000000 || acc.EmployeeCount != 120 || acc.SubSector != "Smelting" || !strings.Contains(acc.Tags, "vip") {
		t.Fatalf("empty columns of the existing company are filled from what was typed: %+v", acc)
	}
	if acc.OwnerID == nil || *acc.OwnerID != e.admin.ID {
		t.Fatalf("an existing owner is not replaced: %v", acc.OwnerID)
	}
	na, _ := d["not_applied"].([]interface{})
	got := map[string]bool{}
	for _, v := range na {
		got[v.(string)] = true
	}
	if !got["strategic_tier"] || !got["status"] || !got["owner_id"] {
		t.Fatalf("what was not applied is listed, so nothing is dropped silently: %s", body)
	}
	if n := countRows(t, e.db, &models.Account{}, "tenant_id = ?", tenant); n != 1 {
		t.Fatalf("no second company: %d", n)
	}
}

func TestStrongMatchOnContactCreateSaysSo(t *testing.T) {
	e := setup(t)
	accountID, contactID := e.makeAccountAndContact(t)
	code, body := e.call(t, e.h.CreateContact, "POST", "", `{"first_name":"Bwalya","last_name":"Mwansa","email":"bwalya.private@mukuba.example.com","mobile":"0966111222","status":"INACTIVE","is_primary":true}`, e.admin, accountID)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("linked: %d %s", code, body)
	}
	d := data(t, body)
	if d["id"] != contactID || d["linked_existing"] != true {
		t.Fatalf("must say it linked to the existing person: %s", body)
	}
	var c models.Contact
	e.db.First(&c, "id = ?", contactID)
	if c.Mobile != "0966111222" {
		t.Fatalf("an empty mobile is filled in on the existing person: %+v", c)
	}
	na, _ := d["not_applied"].([]interface{})
	if len(na) == 0 {
		t.Fatalf("status was not applied and must be reported: %s", body)
	}
}
