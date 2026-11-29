package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/handlers"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/chat"
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const chatTenant = "tenant-chat"

type chatEnv struct {
	e     *echo.Echo
	users map[string]models.User
	docID uuid.UUID
}

// newChatEnv wires the real chat routes (permission guard included) to a test
// database. Users: owner and insider (department A), outsider (department B),
// guest (no documents.read). The one document is department-visible to A only.
func newChatEnv(t *testing.T) *chatEnv {
	t.Helper()
	tdb := testdb.New(t)

	deptA := models.Department{TenantID: chatTenant, Name: "Dept A", Code: "A"}
	deptB := models.Department{TenantID: chatTenant, Name: "Dept B", Code: "B"}
	if err := tdb.Create(&deptA).Error; err != nil {
		t.Fatal(err)
	}
	if err := tdb.Create(&deptB).Error; err != nil {
		t.Fatal(err)
	}

	users := map[string]models.User{}
	mk := func(name, role string, dept *models.Department) {
		u := testdb.User(t, tdb, chatTenant, role)
		if dept != nil {
			u.DepartmentID = &dept.ID
			if err := tdb.Save(&u).Error; err != nil {
				t.Fatal(err)
			}
		}
		users[name] = u
	}
	mk("owner", "user", &deptA)
	mk("insider", "user", &deptA)
	mk("outsider", "user", &deptB)
	mk("guest", "guest", &deptA)

	perm := models.Permission{TenantID: chatTenant, Code: "documents.read", Description: "x"}
	if err := tdb.Create(&perm).Error; err != nil {
		t.Fatal(err)
	}
	if err := tdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT r.id, ?, r.tenant_id FROM roles r WHERE r.slug = 'user' AND r.tenant_id = ?`, perm.ID, chatTenant).Error; err != nil {
		t.Fatal(err)
	}

	doc := models.Document{
		TenantBaseModel: models.TenantBaseModel{TenantID: chatTenant},
		OwnerID:         users["owner"].ID,
		CreatedByID:     users["owner"].ID,
		Title:           "Zambezi Salary Review",
		DocumentType:    "report",
		FilePath:        "x/y.txt",
		FileName:        "y.txt",
		VisibilityLevel: "department",
	}
	if err := tdb.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	link := models.DocumentDepartment{
		TenantBaseModel: models.TenantBaseModel{TenantID: chatTenant},
		DocumentID:      doc.ID, DepartmentID: deptA.ID, IsPrimary: true,
	}
	if err := tdb.Create(&link).Error; err != nil {
		t.Fatal(err)
	}

	logger := zap.NewNop().Sugar()
	svc := services.NewChatService(services.NewDocumentService(), nil, services.NewExtractionService(nil, nil), nil, nil, logger)

	e := echo.New()
	api := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			u, ok := users[c.Request().Header.Get("X-Test-User")]
			if !ok {
				return echo.NewHTTPError(401, "Authentication required")
			}
			c.Set("user_id", u.ID.String())
			c.Set("tenant_id", chatTenant)
			c.Set("tenantID", chatTenant)
			c.Set("db", tdb.Where("tenant_id = ?", chatTenant).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	r := &Router{}
	r.setupChatRoutes(api, chat.NewHandler(handlers.NewChatHandler(svc, logger)))
	return &chatEnv{e: e, users: users, docID: doc.ID}
}

func (c *chatEnv) post(path, user, body string) (int, string) {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	c.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func searchTotal(t *testing.T, body string) int {
	t.Helper()
	var out struct {
		Data struct {
			Results []map[string]any `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("bad body %s: %v", body, err)
	}
	return len(out.Data.Results)
}

func TestChatSearchRespectsDocumentVisibility(t *testing.T) {
	c := newChatEnv(t)
	q := `{"query":"Zambezi"}`

	code, body := c.post("/api/v1/chat/search", "outsider", q)
	if code != http.StatusOK || searchTotal(t, body) != 0 || strings.Contains(body, "Zambezi Salary Review") {
		t.Fatalf("outsider must get no hit, got %d %s", code, body)
	}
	for _, who := range []string{"insider", "owner"} {
		code, body = c.post("/api/v1/chat/search", who, q)
		if code != http.StatusOK || searchTotal(t, body) != 1 {
			t.Fatalf("%s should find the document, got %d %s", who, code, body)
		}
	}
}

func TestChatDetailsHidesInaccessibleDocument(t *testing.T) {
	c := newChatEnv(t)
	good := `{"document_id":"` + c.docID.String() + `"}`
	missing := `{"document_id":"` + uuid.NewString() + `"}`

	code, body := c.post("/api/v1/chat/details", "outsider", good)
	if code != http.StatusNotFound {
		t.Fatalf("outsider should get 404, got %d %s", code, body)
	}
	_, missingBody := c.post("/api/v1/chat/details", "outsider", missing)
	if body != missingBody {
		t.Fatalf("denied and missing documents must look the same: %q vs %q", body, missingBody)
	}
	if code, body = c.post("/api/v1/chat/details", "insider", good); code != http.StatusOK || !strings.Contains(body, "Zambezi Salary Review") {
		t.Fatalf("insider should get details, got %d %s", code, body)
	}
}

func TestChatRoutesRequireDocumentsRead(t *testing.T) {
	c := newChatEnv(t)
	for _, path := range []string{"/api/v1/chat/search", "/api/v1/chat/details", "/api/v1/chat/add-to-calendar"} {
		if code, _ := c.post(path, "guest", `{"query":"Zambezi","document_id":"`+c.docID.String()+`"}`); code != http.StatusForbidden {
			t.Errorf("%s: guest without documents.read got %d, want 403", path, code)
		}
		if code, _ := c.post(path, "", `{}`); code != http.StatusUnauthorized {
			t.Errorf("%s: anonymous got %d, want 401", path, code)
		}
	}
}
