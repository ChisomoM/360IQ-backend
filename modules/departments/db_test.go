package departments_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/departments"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const (
	tenantA = "tenant-a"
	tenantB = "tenant-b"
)

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.NewBase(t)
	if err := departments.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.DocumentWorkflow{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// scoped is the db the tenant middleware hands to handlers.
func scoped(db *gorm.DB, tenant string) *gorm.DB {
	return db.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false})
}

func wantErr(t *testing.T, err, kind error, what string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: want %v, got %v", what, kind, err)
	}
}

func call(t *testing.T, db *gorm.DB, tenant string, fn func(echo.Context) error, method, body string, params ...string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	e.GET("/:a/:b", func(echo.Context) error { return nil }) // makes room for path params
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	var names, values []string
	for i := 0; i+1 < len(params); i += 2 {
		names, values = append(names, params[i]), append(values, params[i+1])
	}
	c.SetParamNames(names...)
	c.SetParamValues(values...)
	c.Set("db", scoped(db, tenant))
	c.Set("tenantID", tenant)
	if err := fn(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

func str(s string) *string { return &s }
func yes(b bool) *bool     { return &b }

func TestDepartmentsAreTenantScoped(t *testing.T) {
	db := newDB(t)
	h := departments.NewHandler()

	// over HTTP: the tenant comes from the request, not from the body
	rec := call(t, db, tenantA, h.CreateDepartment, http.MethodPost, `{"tenant_id":"tenant-b","name":" Finance ","code":"FIN","description":"Money"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Status int               `json:"status"`
		Data   models.Department `json:"data"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	fin := created.Data
	if fin.TenantID != tenantA || fin.Name != "Finance" || !fin.IsActive || created.Status != 0 {
		t.Fatalf("created %+v", fin)
	}
	load := func(id uuid.UUID) models.Department {
		var d models.Department
		db.First(&d, "id = ?", id)
		return d
	}
	stored := load(fin.ID)
	if stored.TenantID != tenantA {
		t.Fatalf("stored in tenant %q", stored.TenantID)
	}

	proc, err := departments.CreateDepartment(scoped(db, tenantA), tenantA, departments.DepartmentInput{Name: "Procurement", Code: "PRC", ParentDeptID: &fin.ID, IsActive: yes(false)})
	if err != nil {
		t.Fatal(err)
	}
	stored = load(proc.ID)
	if stored.IsActive || stored.ParentDeptID == nil || *stored.ParentDeptID != fin.ID {
		t.Fatalf("procurement: active %v parent %v", stored.IsActive, stored.ParentDeptID)
	}
	_, err = departments.CreateDepartment(db, tenantA, departments.DepartmentInput{Name: "Finance 2", Code: "FIN"})
	wantErr(t, err, departments.ErrConflict, "a duplicate code in the tenant")
	_, err = departments.CreateDepartment(db, tenantA, departments.DepartmentInput{Code: "X"})
	wantErr(t, err, departments.ErrInvalid, "no name")
	other, err := departments.CreateDepartment(db, tenantB, departments.DepartmentInput{Name: "Finance", Code: "FIN"})
	if err != nil {
		t.Fatalf("the same code in another tenant: %v", err)
	}
	_, err = departments.CreateDepartment(db, tenantA, departments.DepartmentInput{Name: "Y", Code: "Y", ParentDeptID: &other.ID})
	wantErr(t, err, departments.ErrInvalid, "a parent of another tenant")

	list, err := departments.ListDepartments(scoped(db, tenantA), tenantA)
	if err != nil || len(list) != 2 || list[0].Name != "Finance" {
		t.Fatalf("tenant A lists %d departments (%v)", len(list), err)
	}
	got, err := departments.GetDepartment(scoped(db, tenantA), tenantA, proc.ID)
	if err != nil || got.ParentDept == nil || got.ParentDept.ID != fin.ID {
		t.Fatalf("get with parent: %v", err)
	}
	_, err = departments.GetDepartment(scoped(db, tenantB), tenantB, fin.ID)
	wantErr(t, err, departments.ErrNotFound, "tenant B reading tenant A's department")

	// update
	if err := departments.UpdateDepartment(db, tenantA, fin.ID, departments.DepartmentPatch{Name: str("Finance & Accounts"), Description: str("")}); err != nil {
		t.Fatal(err)
	}
	wantErr(t, departments.UpdateDepartment(db, tenantA, fin.ID, departments.DepartmentPatch{Code: str("PRC")}), departments.ErrConflict, "renaming to a taken code")
	wantErr(t, departments.UpdateDepartment(db, tenantA, fin.ID, departments.DepartmentPatch{ParentDeptID: departments.OptionalID{Set: true, Value: &proc.ID}}),
		departments.ErrInvalid, "a loop in the hierarchy")
	wantErr(t, departments.UpdateDepartment(db, tenantB, fin.ID, departments.DepartmentPatch{Name: str("Hijacked")}), departments.ErrNotFound, "tenant B changing tenant A's department")
	rec = call(t, db, tenantA, h.UpdateDepartment, http.MethodPut, `{"tenant_id":"tenant-b","id":"`+uuid.NewString()+`","parent_dept_id":null,"is_active":false}`, "id", proc.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("update over HTTP: %d %s", rec.Code, rec.Body.String())
	}
	stored = load(proc.ID)
	if stored.TenantID != tenantA || stored.ParentDeptID != nil {
		t.Fatalf("after update: tenant %q parent %v", stored.TenantID, stored.ParentDeptID)
	}
	stored = load(fin.ID)
	if stored.Name != "Finance & Accounts" {
		t.Fatalf("name after update: %q", stored.Name)
	}

	// delete
	wantErr(t, departments.DeleteDepartment(db, tenantB, fin.ID), departments.ErrNotFound, "tenant B deleting tenant A's department")
	rec = call(t, db, tenantB, h.DeleteDepartment, http.MethodDelete, "", "id", fin.ID.String())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("tenant B deleting over HTTP: %d", rec.Code)
	}
	if err := departments.DeleteDepartment(db, tenantA, proc.ID); err != nil {
		t.Fatal(err)
	}
	_, err = departments.GetDepartment(db, tenantA, proc.ID)
	wantErr(t, err, departments.ErrNotFound, "reading a deleted department")
	wantErr(t, departments.DeleteDepartment(db, tenantA, proc.ID), departments.ErrNotFound, "deleting twice")
	if list, _ := departments.ListDepartments(db, tenantA); len(list) != 1 {
		t.Fatalf("after delete tenant A lists %d departments", len(list))
	}
}

func TestDepartmentMembers(t *testing.T) {
	db := newDB(t)
	h := departments.NewHandler()
	dept, err := departments.CreateDepartment(db, tenantA, departments.DepartmentInput{Name: "Registry", Code: "REG"})
	if err != nil {
		t.Fatal(err)
	}
	otherDept, _ := departments.CreateDepartment(db, tenantB, departments.DepartmentInput{Name: "Registry", Code: "REG"})
	ann := testdb.User(t, db, tenantA, "user")
	ben := testdb.User(t, db, tenantA, "user")
	db.Model(&models.User{}).Where("id = ?", ann.ID).Update("first_name", "Annette")
	stranger := testdb.User(t, db, tenantB, "user")

	wantErr(t, departments.AssignUsers(db, tenantA, dept.ID, []uuid.UUID{ann.ID, stranger.ID}), departments.ErrInvalid, "assigning a user of another tenant")
	wantErr(t, departments.AssignUsers(db, tenantB, dept.ID, []uuid.UUID{stranger.ID}), departments.ErrNotFound, "assigning to another tenant's department")
	wantErr(t, departments.AssignUsers(db, tenantA, otherDept.ID, []uuid.UUID{ann.ID}), departments.ErrNotFound, "assigning to a department of tenant B")

	rec := call(t, db, tenantA, h.AssignUsers, http.MethodPost, `{"user_ids":["`+ann.ID.String()+`","`+ben.ID.String()+`","`+ann.ID.String()+`"]}`, "id", dept.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
	}
	// assigning again is harmless
	if err := departments.AssignUsers(scoped(db, tenantA), tenantA, dept.ID, []uuid.UUID{ann.ID}); err != nil {
		t.Fatal(err)
	}
	var rows []models.UserDepartment
	db.Find(&rows)
	if len(rows) != 2 || rows[0].TenantID != tenantA || rows[1].TenantID != tenantA {
		t.Fatalf("assignments: %d", len(rows))
	}

	if err := departments.SetHead(db, tenantA, dept.ID, ann.ID, true); err != nil {
		t.Fatal(err)
	}
	wantErr(t, departments.SetHead(db, tenantA, dept.ID, stranger.ID, true), departments.ErrNotFound, "head who is not a member")
	if err := departments.SetPermissions(db, tenantA, dept.ID, ann.ID, []string{"documents.read", " documents.approve ", "documents.read", ""}); err != nil {
		t.Fatal(err)
	}
	// replacing with a code held before must work (the unique index covers deleted rows)
	if err := departments.SetPermissions(scoped(db, tenantA), tenantA, dept.ID, ann.ID, []string{"documents.read"}); err != nil {
		t.Fatalf("replacing permissions: %v", err)
	}
	wantErr(t, departments.SetPermissions(db, tenantB, dept.ID, ann.ID, []string{"x"}), departments.ErrNotFound, "tenant B setting permissions")

	// members over HTTP with the tenant-scoped db: joins must not make tenant_id ambiguous
	rec = call(t, db, tenantA, h.GetDepartmentUsers, http.MethodGet, "", "id", dept.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("members: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Data struct {
			Items      []departments.DepartmentUser `json:"items"`
			Pagination map[string]int               `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data.Items) != 2 || page.Data.Pagination["total"] != 2 || page.Data.Pagination["limit"] != 20 {
		t.Fatalf("members page: %+v", page.Data)
	}
	for _, m := range page.Data.Items {
		if m.ID == ann.ID && (!m.IsDeptHead || len(m.AssignedPermissions) != 1 || m.AssignedPermissions[0] != "documents.read" || m.Role != "user") {
			t.Fatalf("ann as a member: %+v", m)
		}
		if m.ID == ben.ID && (m.IsDeptHead || m.AssignedPermissions == nil || len(m.AssignedPermissions) != 0) {
			t.Fatalf("ben as a member: %+v", m)
		}
	}
	rec = call(t, db, tenantB, h.GetDepartmentUsers, http.MethodGet, "", "id", dept.ID.String())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("tenant B listing tenant A's members: %d", rec.Code)
	}

	// statistics
	doc := models.Document{OwnerID: ann.ID, CreatedByID: ann.ID, Title: "Minutes", DocumentType: "minutes", DepartmentID: &dept.ID,
		FilePath: "a/minutes.pdf", FileName: "minutes.pdf"}
	doc.TenantID = tenantA
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	wf := models.DocumentWorkflow{DocumentID: doc.ID, InitiatedByID: ann.ID, WorkflowType: "approval", Status: "pending", TotalSteps: 1}
	wf.TenantID = tenantA
	if err := db.Create(&wf).Error; err != nil {
		t.Fatal(err)
	}
	s, err := departments.GetStatistics(scoped(db, tenantA), tenantA, dept.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.TotalMembers != 2 || s.TotalHeads != 1 || s.TotalDocuments != 1 || s.DocumentsPendingApproval != 1 || s.LastActivityAt == nil {
		t.Fatalf("statistics: %+v", s)
	}
	docs, total, err := departments.GetDepartmentDocuments(scoped(db, tenantA), tenantA, dept.ID, departments.Page{Page: 1, Limit: 10})
	if err != nil || total != 1 || len(docs) != 1 {
		t.Fatalf("documents: %d %d %v", total, len(docs), err)
	}
	_, err = departments.GetStatistics(db, tenantB, dept.ID)
	wantErr(t, err, departments.ErrNotFound, "tenant B reading statistics")

	// search
	found, err := departments.SearchUsers(scoped(db, tenantA), tenantA, &dept.ID, "annette", 10)
	if err != nil || len(found) != 1 || !found[0].IsCurrentlyAssigned {
		t.Fatalf("search in department: %+v %v", found, err)
	}
	found, _ = departments.SearchUsers(db, tenantA, &otherDept.ID, "annette", 10)
	if len(found) != 1 || found[0].IsCurrentlyAssigned {
		t.Fatalf("search against another department: %+v", found)
	}
	found, _ = departments.SearchUsers(db, tenantA, nil, "example.com", 10)
	if len(found) != 2 {
		t.Fatalf("global search found %d users of tenant A, want 2 (once each)", len(found))
	}

	// remove, then add back
	wantErr(t, departments.RemoveUser(db, tenantB, dept.ID, ann.ID), departments.ErrNotFound, "tenant B removing a member")
	rec = call(t, db, tenantA, h.RemoveUser, http.MethodDelete, "", "id", dept.ID.String(), "userId", ann.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, db, tenantA, h.RemoveUser, http.MethodDelete, "", "id", dept.ID.String(), "userId", ann.ID.String())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("removing twice: %d", rec.Code)
	}
	var perms int64
	db.Unscoped().Model(&models.DepartmentUserPermission{}).Where("user_id = ?", ann.ID).Count(&perms)
	if perms != 0 {
		t.Fatalf("a removed member keeps %d department permissions", perms)
	}
	if err := departments.AssignUsers(db, tenantA, dept.ID, []uuid.UUID{ann.ID}); err != nil {
		t.Fatalf("adding a removed member back: %v", err)
	}
	users, total, err := departments.GetDepartmentUsers(db, tenantA, dept.ID, departments.Page{})
	if err != nil || total != 2 || len(users) != 2 {
		t.Fatalf("after adding back: %d %d %v", total, len(users), err)
	}
	for _, u := range users {
		if u.ID == ann.ID && u.IsDeptHead {
			t.Fatalf("a member added back starts as a plain member")
		}
	}
}
