# MODULENAME Module

## Overview
The MODULENAME module provides [describe module purpose]. It follows the flat-structure modular monolith pattern with clear separation of concerns.

## Module Structure

```
modules/MODULENAME/
├── models.go       # Unexported domain types (internal to module)
├── public.go       # Exported Service interface, factory functions, DTOs
├── service.go      # Unexported service implementation (stateless, receives db as parameter)
├── handler.go      # Unexported HTTP handlers
└── README.md       # This file
```

## Architecture

### Service Pattern
The `Service` interface defines all operations. The unexported `service` struct implements it:
- Holds reference to `*global.App` for infrastructure access (email, upload, logger)
- **Never** stores a database reference
- All methods receive `db *gorm.DB` as the first parameter (scoped by TenantMiddleware)
- Returns DTOs (data transfer objects) that get wrapped by the standard response format

```go
type service struct {
    app *global.App  // Access to email, upload, config, logger
}

func (s *service) Create(db *gorm.DB, req CreateRequest) (*EntityDTO, error) {
    // db is already scoped to the current tenant by TenantMiddleware
    return &EntityDTO{ID: entity.ID, Name: entity.Name}, nil
}
```

### Handler Pattern
The `Handler` interface defines all HTTP endpoints. The unexported `handler` struct implements it:
- Receives `Service` in the constructor
- Extracts tenant-scoped `db` from context: `db := c.Get("db").(*gorm.DB)`
- Passes `db` to service methods
- Wraps DTOs with the standard response format from `backend/pkg/response`

```go
type handler struct {
    service Service
}

func (h *handler) Create(c echo.Context) error {
    db := c.Get("db").(*gorm.DB)  // From TenantMiddleware
    dto, err := h.service.Create(db, req)
    return c.JSON(http.StatusCreated, response.SuccessWithMessage("Entity created", dto))
}
```

### Response Format
This module returns DTOs which are wrapped by the standard response format from `backend/pkg/response`:

```json
// Success response:
{
  "status": 0,
  "message": "Entity created",
  "data": { "id": "...", "name": "..." }
}

// Error response:
{
  "status": 1,
  "message": "Failed to create entity",
  "data": null
}
```

### Factory Functions (in public.go)
```go
// Create service with access to shared infrastructure
svc := MODULENAME.NewService(app)

// Create handler with the service
hdlr := MODULENAME.NewHandler(svc)
```

## Usage in main.go

```go
// Initialize the module service with shared app infrastructure
moduleService := MODULENAME.NewService(app)
moduleHandler := MODULENAME.NewHandler(moduleService)

// Register routes (in routes/router.go)
g := e.Group("/api/v1/module")
g.POST("", moduleHandler.Create)
g.GET("/:id", moduleHandler.Get)
g.GET("", moduleHandler.List)
g.PUT("/:id", moduleHandler.Update)
g.DELETE("/:id", moduleHandler.Delete)
```

## Multi-Tenancy Guarantees

- ✅ DB access is always per-request and scoped by `TenantMiddleware`
- ✅ Service layer is stateless regarding DB (only holds `*global.App`)
- ✅ All data operations automatically filtered by `tenant_id` (WHERE clause applied by TenantMiddleware)

## Dependencies

- **Infrastructure:** Accessed via `s.app.Email`, `s.app.Upload`, `s.app.Logger`, `s.app.Config`
- **Service-to-Service:** Use explicit interface parameters in factory functions (not stored in struct)

Example (if this module needs RBAC):
```go
func NewService(app *global.App, rbacService rbac.Service) Service {
    return &service{app: app, rbacSvc: rbacService}
}
```

## Testing

### Unit Tests
```go
// Unit test with mock/stub app
svc := &service{
    app: &global.App{
        Logger: mockLogger,
        Config: mockConfig,
        Email:  mockEmailService,
    },
}

dto, err := svc.Create(mockDB, CreateRequest{Name: "test"})
assert.Nil(err)
assert.Equal("test", dto.Name)
```

### Integration Tests
```go
// Integration test with real app
svc := MODULENAME.NewService(app)
dto, err := svc.Create(tenantDB, CreateRequest{Name: "test"})
assert.Nil(err)
assert.Equal("test", dto.Name)
```

## Key Rules

1. **DB Rule:** Service struct has `*global.App`, not `*gorm.DB`. All methods receive `db` as a parameter.
2. **No Initialization Side Effects:** Factory functions create empty, ready-to-use instances.
3. **Explicit Dependencies:** If a module needs another service (e.g., RBAC), pass it as a constructor parameter.
4. **Handler DB Extraction:** Always use `db := c.Get("db").(*gorm.DB)` at the start of handler methods.
