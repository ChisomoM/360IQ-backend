// Package MODULENAME provides MODULENAME functionality.
// This is a flat-structure module with no internal/ subdirectory.
// Files:
//   - models.go: unexported domain types
//   - public.go: exported Service interface, factory, DTOs
//   - service.go: unexported service implementation with app *global.App
//   - handler.go: unexported HTTP handlers (receives service in constructor)
//   - README.md: module documentation
//
// NOTE: HTTP responses use the standard response wrapper (backend/pkg/response).
// This module only defines DTOs that become the "data" field in responses.
// Example: response.Success(entityDTO, "Entity created")
package MODULENAME

// Model example — unexported, internal to module
type domainModel struct {
	ID   string
	Name string
}

// DTO example — exported in public.go, used for HTTP I/O
type CreateRequest struct {
	Name string `json:"name"`
}

// EntityDTO is the data transfer object for HTTP responses.
// This gets wrapped by the standard response format (backend/pkg/response).
// Example response: { "status": 0, "message": "success", "data": EntityDTO }
type EntityDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
