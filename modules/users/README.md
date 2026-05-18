# Users Module

The Users module manages user accounts, profiles, and basic user operations within UNIDIMS.

## Module Structure

```
modules/users/
  public.go       # Exported Service/Handler interfaces, DTOs, factories
  service.go      # Unexported service implementation (business logic)
  handler.go      # Unexported HTTP handlers
  models.go       # Domain types (unexported) and exported DTOs
  README.md       # This file
```

## Architecture

The module follows the hybrid architecture pattern:
- **Service struct:** `type service struct { app *global.App }` (NOT db)
- **DB as parameter:** `func (s *service) GetUserByID(db *gorm.DB, userID uuid.UUID) (*UserDTO, error)`
- **Handler extraction:** `db := c.Get("db").(*gorm.DB)` (tenant-scoped from middleware)
- **Response format:** All responses wrapped with `response.Success()` or `response.Error()`

## API Endpoints

### Public Endpoints (Authenticated)

**GET /api/v1/users/:id** — Get user by ID
- Permission: None (users can view their own profile)
- Response: `UserDTO`

**GET /api/v1/profile** — Get current user's profile
- Permission: None (authenticated users)
- Response: `UserDTO`

**PUT /api/v1/profile** — Update current user's profile
- Permission: None (users can update themselves)
- Request: `UpdateUserRequest`
- Response: `UserDTO`

**PUT /api/v1/users/:id** — Update user information
- Permission: `users.update` or self
- Request: `UpdateUserRequest`
- Response: `UserDTO`

### Admin Endpoints

**GET /api/v1/admin/users** — List users with pagination
- Permission: `admin.users.list`
- Query params: `page`, `limit`, `role_slug`, `is_active`, `email`, `department_id`
- Response: `UserListDTO`

**POST /api/v1/admin/users** — Create new user
- Permission: `admin.users.create`
- Request: `CreateUserRequest`
- Response: `UserDTO`

**PATCH /api/v1/admin/users/:id/status** — Update user status
- Permission: `admin.users.update`
- Request: `UpdateUserStatusRequest`
- Response: `UserDTO`

**DELETE /api/v1/admin/users/:id** — Delete user
- Permission: `admin.users.delete`
- Response: Success message

## Data Transfer Objects

### UserDTO
```json
{
  "id": "uuid",
  "email": "user@example.com",
  "first_name": "John",
  "last_name": "Doe",
  "role_slug": "admin",
  "account_type": "staff",
  "tenant_id": "tenant-id",
  "department_id": "dept-uuid",
  "department_name": "IT Department",
  "is_active": true,
  "is_verified": true,
  "created_at": "2026-05-18T...",
  "updated_at": "2026-05-18T..."
}
```

## Multi-Tenancy

- Middleware provides tenant-scoped DB: `WHERE tenant_id = ?`
- Service methods receive DB as parameter
- All queries automatically filtered to tenant
- No cross-tenant data access

## Error Handling

- `404 Not Found` — User doesn't exist
- `400 Bad Request` — Invalid request payload
- `401 Unauthorized` — Not authenticated
- `403 Forbidden` — Insufficient permissions
- `500 Internal Server Error` — Database or system error

## Testing Example

```go
func TestGetUserByID(t *testing.T) {
    app := &global.App{Logger: mockLogger, Config: mockConfig}
    svc := users.NewService(app)
    
    // Tenant-scoped DB from context
    db := setupTestDB().Where("tenant_id = ?", "test-tenant")
    
    userID := uuid.New()
    dto, err := svc.GetUserByID(db, userID)
    if err != nil {
        t.Fatalf("Expected no error, got %v", err)
    }
    if dto.Email != "test@example.com" {
        t.Errorf("Expected test@example.com, got %s", dto.Email)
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
7. ✅ Password never returned in DTOs (no password field)
8. ✅ Privilege escalation checks for super_admin role creation

## Dependencies

- `backend/global` — App infrastructure
- `backend/models` — User and Department models
- `backend/pkg/response` — Standard response format
- `gorm.io/gorm` — Database ORM
- `github.com/labstack/echo/v4` — Web framework
- `golang.org/x/crypto/bcrypt` — Password hashing

## Future Enhancements

- Email verification workflow
- Password reset functionality
- Avatar/profile picture management
- User activity audit trail
- Batch user import from CSV
- User deactivation vs hard delete
