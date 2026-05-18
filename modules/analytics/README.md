# Analytics Module

The Analytics module provides comprehensive document and workflow analytics for UNIDIMS, including dashboard statistics, trend analysis, and export capabilities.

## Module Structure

```
modules/analytics/
  public.go       # Exported Service/Handler interfaces, DTOs, factories
  service.go      # Unexported service implementation (business logic)
  handler.go      # Unexported HTTP handlers
  models.go       # Domain types (unexported) and exported DTOs
  README.md       # This file
```

## Architecture

### Package Structure

- **Package:** `analytics` (all files use `package analytics`)
- **Unexported types:** `service`, `handler`, and helper functions (lowercase) are not accessible outside the module
- **Exported types:** `Service` interface, `Handler` interface, DTOs, and factory functions are accessible to other modules

### Service Pattern

```go
// Service struct (unexported, package-private)
type service struct {
    app *global.App  // Access to infrastructure: config, logger, email, upload
}

// Factory function (exported)
func NewService(app *global.App) Service {
    return &service{app: app}
}
```

**Key Rules:**
1. Service receives `*global.App`, not individual services
2. DB is passed as a method parameter (tenant-scoped from context): `func (s *service) GetDashboardStats(db *gorm.DB, ...)`
3. Service never stores DB — DB is per-request
4. Multi-tenancy is enforced by middleware (tenant_id WHERE clause in db)

### Response Format

All DTOs are wrapped by the standard response format from `backend/pkg/response`:

```go
// HTTP response structure
{
    "status": 0,                    // 0 = success, 1 = error
    "message": "Metrics retrieved",
    "data": {
        "total_documents": 42,      // DashboardStatsDTO wrapped here
        "total_active": 35,
        ...
    }
}
```

## API Endpoints

### GET /api/v1/analytics/dashboard

Returns aggregated document and workflow analytics dashboard.

**Permissions:** `analytics.read`

**Response:** `DashboardStatsDTO` (wrapped in standard response)

```json
{
    "status": 0,
    "message": "Success",
    "data": {
        "total_documents": 250,
        "total_active": 200,
        "total_archived": 50,
        "by_type": [
            {"key": "PDF", "count": 150},
            {"key": "DOCX", "count": 100}
        ],
        "by_status": [...],
        "by_visibility": [...],
        "upload_trend": [...],
        "by_department": [...],
        "workflow_stats": {...},
        "top_uploaders": [...],
        "signature_stats": {...}
    }
}
```

### GET /api/v1/analytics/export/csv

Exports document list as CSV file.

**Permissions:** `analytics.export`

**Query Parameters:**
- `start_date` (optional): `YYYY-MM-DD` format
- `end_date` (optional): `YYYY-MM-DD` format
- `department_id` (optional): Filter by department
- `limit` (optional): Max records to export
- `offset` (optional): Pagination offset

**Response:** CSV file attachment

### GET /api/v1/analytics/export/pdf

Exports analytics dashboard as PDF report.

**Permissions:** `analytics.export`

**Response:** PDF file attachment

## Data Types

### DashboardStatsDTO

Main dashboard analytics response containing:
- `total_documents`, `total_active`, `total_archived`: Document counts
- `by_type`: Documents grouped by type
- `by_status`: Documents grouped by status
- `by_visibility`: Documents grouped by visibility level
- `upload_trend`: Monthly upload trend (last 6 months)
- `by_department`: Department statistics
- `workflow_stats`: Workflow status aggregation
- `top_uploaders`: Top 10 uploaders with document counts
- `signature_stats`: Signature request aggregation

### DocumentListDTO

Represents a document in export context:
- `id`, `title`, `document_type`, `category`
- `status`, `visibility_level`
- `department_name`, `owner_full_name`, `owner_email`
- `file_size`, `created_at`

## Multi-Tenancy

The analytics module maintains strict multi-tenancy via:

1. **Tenant-Scoped DB:** Middleware extracts tenant_id and applies `WHERE tenant_id = ?` to all queries
2. **DB as Parameter:** Service methods receive db as parameter: `GetDashboardStats(db *gorm.DB, tenantID string, actor interface{})`
3. **Actor-Based Filtering:** Department scoping is applied per actor (super_admin/admin have global access; others scoped to their primary department)

Example from `scopeDocumentQuery`:
```go
// Regular users are scoped to their primary department
if user.DepartmentID != nil {
    return query.Where(
        "EXISTS (SELECT 1 FROM document_departments dd WHERE ...)",
        user.DepartmentID,
    )
}
```

## Testing

### Unit Test Example

```go
import (
    "backend/global"
    "backend/modules/analytics"
    "testing"
)

func TestGetDashboardStats(t *testing.T) {
    // Create mock App
    app := &global.App{
        Logger: mockLogger,
        Config: mockConfig,
    }
    
    // Create service
    svc := analytics.NewService(app)
    
    // Create tenant-scoped DB (typically done by middleware in tests)
    db := setupTestDB()
    db = db.Where("tenant_id = ?", "test-tenant")
    
    // Create mock actor
    actor := &models.User{
        RoleSlug:     "admin",
        DepartmentID: nil,
    }
    
    // Call service
    dto, err := svc.GetDashboardStats(db, "test-tenant", actor)
    if err != nil {
        t.Fatalf("Expected no error, got %v", err)
    }
    
    // Assertions
    if dto.TotalDocuments != 42 {
        t.Errorf("Expected 42 documents, got %d", dto.TotalDocuments)
    }
}
```

### Integration Test Example

```go
func TestAnalyticsEndpoint(t *testing.T) {
    // Setup full app and handler
    app := setupTestApp()
    svc := analytics.NewService(app)
    handler := analytics.NewHandler(svc)
    
    // Make HTTP request
    req := httptest.NewRequest("GET", "/api/v1/analytics/dashboard", nil)
    req.Header.Set("X-Tenant-ID", "test-tenant")
    req.Header.Set("Authorization", "Bearer " + testToken)
    
    // Verify response
    if rec.Code != http.StatusOK {
        t.Errorf("Expected 200, got %d", rec.Code)
    }
}
```

## Key Rules

1. ✅ Service struct contains `app *global.App` (NOT db)
2. ✅ Service methods receive `db *gorm.DB` as first parameter
3. ✅ Handler extracts db from context: `db := c.Get("db").(*gorm.DB)`
4. ✅ All responses wrapped with `response.Success()` or `response.Error()`
5. ✅ DTOs are exported, domain models are unexported
6. ✅ Multi-tenancy enforced by middleware (tenant_id WHERE clause)
7. ✅ Actor-based filtering applied in service methods
8. ✅ No DB field in service struct (tenant isolation guaranteed by type system)

## Dependencies

- `backend/global` — App infrastructure
- `backend/models` — Domain models (Document, User, etc.)
- `backend/pkg/response` — Standard response format
- `gorm.io/gorm` — Database ORM
- `github.com/labstack/echo/v4` — Web framework
- `github.com/go-pdf/fpdf` — PDF generation

## Future Enhancements

- Caching for frequently accessed aggregations
- Real-time metrics via WebSockets
- Custom report builder
- Email scheduling for reports
- Advanced date range filtering
- User activity tracking integration
