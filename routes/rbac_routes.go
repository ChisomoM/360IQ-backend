package routes

import (
	"backend/handlers"
	"backend/middleware"
	"backend/modules/admin"
	"backend/modules/maker_checker"

	"github.com/labstack/echo/v4"
)

// setupRBACRoutes registers all RBAC redesign routes
func (r *Router) setupRBACRoutes(
	api *echo.Group,
	rbacHandler *handlers.RBACHandler,
	permissionHandler *handlers.PermissionHandler,
	userOverrideHandler *handlers.UserOverrideHandler,
	userDepartmentHandler *handlers.UserDepartmentHandler,
	adminUserHandler admin.Handler,
	makerCheckerHandler maker_checker.Handler,
) {
	// Self-service: any authenticated user can fetch their own resolved permissions.
	// No RequirePermission guard — JWTMiddleware on the api group is sufficient.
	api.GET("/me/permissions", rbacHandler.GetMyPermissions)

	// Admin-only routes group
	admin := api.Group("/admin")

	// ===== Roles & Permissions =====
	// GET /api/v1/admin/roles - List all system roles
	admin.GET("/roles", rbacHandler.ListRoles, middleware.RequirePermission("roles.read"))

	// GET /api/v1/admin/roles/:slug - Get role by slug
	admin.GET("/roles/:slug", rbacHandler.GetRoleBySlug, middleware.RequirePermission("roles.read"))

	// PUT /api/v1/admin/roles/:slug/permissions - Update role permissions
	admin.PUT("/roles/:slug/permissions", rbacHandler.UpdateRolePermissions, middleware.RequirePermission("roles.manage"))

	// PUT /api/v1/admin/roles/:slug/permissions/:permissionId - Grant permission to role
	admin.PUT("/roles/:slug/permissions/:permissionId", rbacHandler.GrantPermissionToRole, middleware.RequirePermission("roles.manage"))

	// DELETE /api/v1/admin/roles/:slug/permissions/:permissionId - Revoke permission from role
	admin.DELETE("/roles/:slug/permissions/:permissionId", rbacHandler.RevokePermissionFromRole, middleware.RequirePermission("roles.manage"))

	// GET /api/v1/admin/users/:userId/permissions/resolved - Get resolved permissions for user
	admin.GET("/users/:userId/permissions/resolved", rbacHandler.ResolveUserPermissions, middleware.RequirePermission("users.read"))

	// ===== Permissions Management =====
	// GET /api/v1/admin/permissions - List all permissions
	admin.GET("/permissions", permissionHandler.ListPermissions, middleware.RequirePermission("permissions.read"))

	// POST /api/v1/admin/permissions - Create new permission
	admin.POST("/permissions", permissionHandler.CreatePermission, middleware.RequirePermission("permissions.create"))

	// GET /api/v1/admin/permissions/:code - Get permission by code
	admin.GET("/permissions/:code", permissionHandler.GetPermissionByCode, middleware.RequirePermission("permissions.read"))

	// ===== User Permission Overrides =====
	// POST /api/v1/admin/users/:userId/overrides - Create permission override
	admin.POST("/users/:userId/overrides", userOverrideHandler.CreateOverride, middleware.RequirePermission("users.update"))

	// GET /api/v1/admin/users/:userId/overrides - List user overrides
	admin.GET("/users/:userId/overrides", userOverrideHandler.GetUserOverrides, middleware.RequirePermission("users.read"))

	// DELETE /api/v1/admin/users/:userId/overrides/:overrideId - Delete single override
	admin.DELETE("/users/:userId/overrides/:overrideId", userOverrideHandler.DeleteOverride, middleware.RequirePermission("users.update"))

	// DELETE /api/v1/admin/users/:userId/overrides - Clear all user overrides
	admin.DELETE("/users/:userId/overrides", userOverrideHandler.DeleteAllUserOverrides, middleware.RequirePermission("users.update"))

	// ===== User Department Assignments =====
	// POST /api/v1/admin/users/:userId/departments - Assign user to department
	admin.POST("/users/:userId/departments", userDepartmentHandler.AssignToDepartment, middleware.RequirePermission("users.update"))

	// GET /api/v1/admin/users/:userId/departments - List user departments
	admin.GET("/users/:userId/departments", userDepartmentHandler.GetUserDepartments, middleware.RequirePermission("users.read"))

	// DELETE /api/v1/admin/users/:userId/departments/:deptId - Remove department assignment
	admin.DELETE("/users/:userId/departments/:deptId", userDepartmentHandler.RemoveFromDepartment, middleware.RequirePermission("users.update"))

	// ===== Admin User Management =====
	// POST /api/v1/admin/users - Create new user
	admin.POST("/users", adminUserHandler.CreateUser, middleware.RequirePermission("users.create"))

	// GET /api/v1/admin/users - List users with pagination
	admin.GET("/users", adminUserHandler.ListUsers, middleware.RequirePermission("users.read"))

	// GET /api/v1/admin/users/:userId - Get user by ID
	admin.GET("/users/:userId", adminUserHandler.GetUserByID, middleware.RequirePermission("users.read"))

	// PUT /api/v1/admin/users/:userId - Update user
	admin.PUT("/users/:userId", adminUserHandler.UpdateUser, middleware.RequirePermission("users.update"))

	// PUT /api/v1/admin/users/:userId/role - Update user role
	admin.PUT("/users/:userId/role", adminUserHandler.UpdateUserRole, middleware.RequirePermission("users.update"))

	// DELETE /api/v1/admin/users/:userId - Delete user
	admin.DELETE("/users/:userId", adminUserHandler.DeleteUser, middleware.RequirePermission("users.delete"))

	// POST /api/v1/admin/users/:userId/password - Change user password
	admin.POST("/users/:userId/password", adminUserHandler.ChangePassword, middleware.RequirePermission("users.update"))

	// POST /api/v1/admin/users/:userId/toggle-status - Toggle user active status
	admin.POST("/users/:userId/toggle-status", adminUserHandler.ToggleUserStatus, middleware.RequirePermission("users.update"))

	// ===== Maker-Checker Rules (Admin Management) =====
	// GET /api/v1/admin/maker-checker/action-codes - List available action codes
	admin.GET("/maker-checker/action-codes", makerCheckerHandler.GetActionCodes, middleware.RequirePermission("maker_checker.read"))

	// POST /api/v1/admin/maker-checker/rules - Create MC rule
	admin.POST("/maker-checker/rules", makerCheckerHandler.CreateRule, middleware.RequirePermission("maker_checker.manage"))

	// GET /api/v1/admin/maker-checker/rules - List MC rules
	admin.GET("/maker-checker/rules", makerCheckerHandler.GetRules, middleware.RequirePermission("maker_checker.read"))

	// GET /api/v1/admin/maker-checker/rules/:ruleId - Get MC rule by ID
	admin.GET("/maker-checker/rules/:ruleId", makerCheckerHandler.GetRuleByID, middleware.RequirePermission("maker_checker.read"))

	// PUT /api/v1/admin/maker-checker/rules/:ruleId - Update MC rule
	admin.PUT("/maker-checker/rules/:ruleId", makerCheckerHandler.UpdateRule, middleware.RequirePermission("maker_checker.manage"))

	// POST /api/v1/admin/maker-checker/rules/:ruleId/toggle - Toggle MC rule
	admin.POST("/maker-checker/rules/:ruleId/toggle", makerCheckerHandler.ToggleRule, middleware.RequirePermission("maker_checker.manage"))

	// DELETE /api/v1/admin/maker-checker/rules/:ruleId - Delete MC rule
	admin.DELETE("/maker-checker/rules/:ruleId", makerCheckerHandler.DeleteRule, middleware.RequirePermission("maker_checker.manage"))

	// ===== Maker-Checker Requests (All Users) =====
	// POST /api/v1/maker-checker/requests - Create MC request
	api.POST("/maker-checker/requests", makerCheckerHandler.CreateRequest, middleware.RequirePermission("maker_checker.request"))

	// GET /api/v1/maker-checker/requests - List MC requests
	api.GET("/maker-checker/requests", makerCheckerHandler.GetRequests, middleware.RequirePermission("maker_checker.read"))

	// GET /api/v1/maker-checker/requests/:requestId - Get MC request by ID
	api.GET("/maker-checker/requests/:requestId", makerCheckerHandler.GetRequestByID, middleware.RequirePermission("maker_checker.read"))

	// POST /api/v1/maker-checker/requests/:requestId/approve - Approve MC request
	api.POST("/maker-checker/requests/:requestId/approve", makerCheckerHandler.ApproveRequest, middleware.RequirePermission("maker_checker.approve"))

	// POST /api/v1/maker-checker/requests/:requestId/reject - Reject MC request
	api.POST("/maker-checker/requests/:requestId/reject", makerCheckerHandler.RejectRequest, middleware.RequirePermission("maker_checker.reject"))

	// POST /api/v1/maker-checker/requests/:requestId/execute - Execute approved MC request
	api.POST("/maker-checker/requests/:requestId/execute", makerCheckerHandler.ExecuteRequest, middleware.RequirePermission("maker_checker.approve"))
}
