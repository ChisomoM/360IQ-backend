package services

import (
	"backend/models"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type DashboardService struct{}

func NewDashboardService() *DashboardService {
	return &DashboardService{}
}

// GetVisibleCards returns cards visible to the user based on their permissions.
// Each card defines required permissions; user sees the card if they have all required permissions.
func (s *DashboardService) GetVisibleCards(
	db *gorm.DB,
	user *models.User,
	tenantID string,
) ([]models.DashboardCardResponse, error) {
	// Build permission map for this user
	permMap := s.buildUserPermissionMap(db, user)

	// Query all enabled card definitions for this tenant
	var cards []models.DashboardCardDefinition
	if err := db.
		Where("tenant_id = ? AND enabled = true", tenantID).
		Order("layout_zone ASC, order_index ASC").
		Find(&cards).Error; err != nil {
		return nil, fmt.Errorf("failed to query card definitions: %w", err)
	}

	var result []models.DashboardCardResponse
	for _, card := range cards {
		// Check if user has all required permissions for this card
		if !s.userHasRequiredPermissions(card.RequiredPermissions, permMap) {
			continue
		}

		config := json.RawMessage("{}")
		if card.Config != "" {
			config = json.RawMessage(card.Config)
		}

		// Populate card data based on card type
		data := s.populateCardData(db, card, tenantID)

		result = append(result, models.DashboardCardResponse{
			CardID:     card.CardID,
			Title:      card.Title,
			CardType:   card.CardType,
			LayoutZone: card.LayoutZone,
			OrderIndex: card.OrderIndex,
			Data:       data,
			Config:     config,
		})
	}

	if result == nil {
		result = []models.DashboardCardResponse{}
	}
	return result, nil
}

// buildUserPermissionMap creates a map of all permissions this user has
func (s *DashboardService) buildUserPermissionMap(db *gorm.DB, user *models.User) map[string]bool {
	permMap := make(map[string]bool)

	// Fetch role by slug to get permissions. Roles are per-tenant; we rely on
	// the middleware-scoped db (WHERE tenant_id = ?) to keep this query bound
	// to the current tenant. Adding tenant_id explicitly as defense-in-depth.
	if user.RoleSlug != "" {
		var role models.Role
		if err := db.
			Preload("Permissions").
			Where("tenant_id = ? AND slug = ? AND is_system = ?", user.TenantID, user.RoleSlug, true).
			First(&role).Error; err == nil {
			// Add role permissions
			for _, p := range role.Permissions {
				permMap[p.Code] = true
			}
		}
	}

	// Apply overrides (can grant or revoke permissions)
	for _, override := range user.PermissionOverrides {
		if override.Granted {
			permMap[override.Permission.Code] = true
		} else {
			delete(permMap, override.Permission.Code)
		}
	}

	return permMap
}

// userHasRequiredPermissions checks if user has all permissions in the required list
func (s *DashboardService) userHasRequiredPermissions(requiredPermissionsJSON string, permMap map[string]bool) bool {
	if requiredPermissionsJSON == "" || requiredPermissionsJSON == "[]" {
		// No permissions required - card is visible to everyone
		return true
	}

	var requiredPerms []string
	if err := json.Unmarshal([]byte(requiredPermissionsJSON), &requiredPerms); err != nil {
		// If we can't parse the permissions JSON, deny access to be safe
		return false
	}

	// User must have ALL required permissions
	for _, perm := range requiredPerms {
		if !permMap[perm] {
			return false
		}
	}

	return true
}

// GetVisibleCardsGroupedByZone returns visible cards grouped by layout zone
func (s *DashboardService) GetVisibleCardsGroupedByZone(
	db *gorm.DB,
	user *models.User,
	tenantID string,
) (*models.DashboardCardsGroupedByZone, error) {
	cards, err := s.GetVisibleCards(db, user, tenantID)
	if err != nil {
		return nil, err
	}

	grouped := &models.DashboardCardsGroupedByZone{
		Top:    []models.DashboardCardResponse{},
		Side:   []models.DashboardCardResponse{},
		Middle: []models.DashboardCardResponse{},
	}

	for _, card := range cards {
		switch card.LayoutZone {
		case "top":
			grouped.Top = append(grouped.Top, card)
		case "side":
			grouped.Side = append(grouped.Side, card)
		case "middle":
			grouped.Middle = append(grouped.Middle, card)
		}
	}

	return grouped, nil
}

// populateCardData fetches live data for a card based on its type
func (s *DashboardService) populateCardData(
	db *gorm.DB,
	def models.DashboardCardDefinition,
	tenantID string,
) interface{} {
	thresholdDays := 7
	if def.Config != "" {
		var cfgMap map[string]interface{}
		if err := json.Unmarshal([]byte(def.Config), &cfgMap); err == nil {
			if td, ok := cfgMap["threshold_days"].(float64); ok {
				thresholdDays = int(td)
			}
		}
	}

	switch def.CardType {
	case "escalations":
		// Escalations card: show all pending items (user permissions already filtered)
		data, err := s.GetEscalations(db, tenantID, thresholdDays)
		if err != nil || data == nil {
			return []models.EscalationItem{}
		}
		return data

	case "metric":
		data, err := s.GetApprovalMetrics(db, tenantID)
		if err != nil {
			return map[string]interface{}{}
		}
		return data

	case "bottleneck":
		data, err := s.GetBottleneckAnalysis(db, tenantID)
		if err != nil {
			return map[string]interface{}{}
		}
		return data

	default:
		return nil
	}
}

// GetEscalations returns documents with pending approvals exceeding threshold_days for the tenant
func (s *DashboardService) GetEscalations(
	db *gorm.DB,
	tenantID string,
	thresholdDays int,
) ([]models.EscalationItem, error) {
	thresholdTime := time.Now().AddDate(0, 0, -thresholdDays)

	var escalations []models.EscalationItem

	rows := db.
		Table("workflow_steps").
		Joins("JOIN document_workflows ON document_workflows.id = workflow_steps.workflow_id").
		Joins("JOIN documents ON documents.id = document_workflows.document_id").
		Joins("JOIN document_departments dd ON dd.document_id = documents.id AND dd.is_primary = true AND dd.deleted_at IS NULL").
		Joins("JOIN departments ON departments.id = dd.department_id").
		Joins("LEFT JOIN users ON users.id = workflow_steps.approver_user_id").
		Where("workflow_steps.status = ?", "pending").
		Where("workflow_steps.created_at < ?", thresholdTime).
		Where("documents.tenant_id = ?", tenantID).
		Select(
			"documents.id as document_id",
			"documents.title as document_title",
			"documents.document_type as document_type",
			"dd.department_id::text as department_id",
			"departments.name as department_name",
			"workflow_steps.step_number as current_stage",
			"workflow_steps.approver_user_id as current_approver_id",
			"coalesce(users.first_name || ' ' || users.last_name, 'Unassigned') as approver_name",
			"EXTRACT(DAY FROM now() - workflow_steps.created_at)::int as days_pending",
			"workflow_steps.created_at as created_at",
			"documents.created_at as document_created_at",
		)

	if err := rows.Scan(&escalations).Error; err != nil {
		return nil, fmt.Errorf("failed to query escalations: %w", err)
	}

	for i := range escalations {
		if escalations[i].DaysPending > 14 {
			escalations[i].Status = "critical"
		} else if escalations[i].DaysPending > 7 {
			escalations[i].Status = "urgent"
		} else {
			escalations[i].Status = "pending"
		}
	}

	return escalations, nil
}

// GetApprovalMetrics returns approval statistics for the entire tenant
func (s *DashboardService) GetApprovalMetrics(
	db *gorm.DB,
	tenantID string,
) (map[string]interface{}, error) {
	// Query all approvals for this tenant
	baseQuery := func() *gorm.DB {
		return db.Model(&models.DocumentWorkflow{}).
			Joins("JOIN documents ON documents.id = document_workflows.document_id").
			Where("documents.tenant_id = ?", tenantID)
	}

	var totalApprovals, approved, rejected, pending int64
	var averageDays float64

	baseQuery().Count(&totalApprovals)
	baseQuery().Where("document_workflows.status = ?", "approved").Count(&approved)
	baseQuery().Where("document_workflows.status = ?", "rejected").Count(&rejected)
	baseQuery().Where("document_workflows.status = ?", "pending").Count(&pending)

	baseQuery().
		Where("document_workflows.status = ?", "approved").
		Where("document_workflows.completed_at IS NOT NULL").
		Select("AVG(EXTRACT(DAY FROM document_workflows.completed_at - document_workflows.created_at))").
		Scan(&averageDays)

	return map[string]interface{}{
		"total_approvals": totalApprovals,
		"approved":        approved,
		"rejected":        rejected,
		"pending":         pending,
		"average_days":    averageDays,
	}, nil
}

// GetDepartmentPerformance returns performance metrics per department
func (s *DashboardService) GetDepartmentPerformance(
	db *gorm.DB,
	tenantID string,
) ([]map[string]interface{}, error) {
	var results []struct {
		DepartmentID   string
		DepartmentName string
		TotalDocuments int64
		ApprovedCount  int64
		RejectedCount  int64
		PendingCount   int64
		ApprovalRate   float64
	}

	// Query per-department stats using primary department attribution
	rows := db.
		Table("documents").
		Joins("JOIN document_departments dd ON dd.document_id = documents.id AND dd.is_primary = true AND dd.deleted_at IS NULL").
		Joins("JOIN departments ON departments.id = dd.department_id").
		Where("documents.tenant_id = ?", tenantID).
		Select(
			"departments.id::text as department_id",
			"departments.name as department_name",
			"count(*) as total_documents",
			"sum(case when documents.status = 'approved' then 1 else 0 end) as approved_count",
			"sum(case when documents.status = 'rejected' then 1 else 0 end) as rejected_count",
			"sum(case when documents.status = 'pending' then 1 else 0 end) as pending_count",
		).
		Group("departments.id, departments.name").
		Scan(&results)

	if rows.Error != nil {
		return nil, fmt.Errorf("failed to query department performance: %w", rows.Error)
	}

	var response []map[string]interface{}
	for _, r := range results {
		approvalRate := 0.0
		if r.TotalDocuments > 0 {
			approvalRate = float64(r.ApprovedCount) / float64(r.TotalDocuments) * 100
		}
		response = append(response, map[string]interface{}{
			"department_id":   r.DepartmentID,
			"department_name": r.DepartmentName,
			"total_documents": r.TotalDocuments,
			"approved":        r.ApprovedCount,
			"rejected":        r.RejectedCount,
			"pending":         r.PendingCount,
			"approval_rate":   approvalRate,
		})
	}

	return response, nil
}

// GetBottleneckAnalysis returns which workflow stages cause delays for the entire tenant
func (s *DashboardService) GetBottleneckAnalysis(
	db *gorm.DB,
	tenantID string,
) (map[string]interface{}, error) {
	var results []struct {
		StepNumber      int
		PendingCount    int64
		AverageDaysHeld float64
	}

	rows := db.
		Table("workflow_steps").
		Joins("JOIN document_workflows ON document_workflows.id = workflow_steps.workflow_id").
		Joins("JOIN documents ON documents.id = document_workflows.document_id").
		Where("workflow_steps.status = ?", "pending").
		Where("documents.tenant_id = ?", tenantID).
		Select(
			"workflow_steps.step_number",
			"count(*) as pending_count",
			"AVG(EXTRACT(DAY FROM now() - workflow_steps.created_at)) as average_days_held",
		).
		Group("workflow_steps.step_number").
		Order("pending_count DESC")

	if err := rows.Scan(&results).Error; err != nil {
		return nil, fmt.Errorf("failed to query bottleneck analysis: %w", err)
	}

	return map[string]interface{}{
		"bottlenecks": results,
	}, nil
}

// UpdateCardDefinition updates an existing card definition with new properties
func (s *DashboardService) UpdateCardDefinition(
	db *gorm.DB,
	tenantID string,
	cardID string,
	req models.UpdateCardDefinitionRequest,
) (*models.DashboardCardDefinition, error) {
	// Find the card definition
	var card models.DashboardCardDefinition
	if err := db.
		Where("tenant_id = ? AND card_id = ?", tenantID, cardID).
		First(&card).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, fmt.Errorf("card definition not found")
		}
		return nil, fmt.Errorf("failed to query card definition: %w", err)
	}

	// Validate layout zone if specified
	if req.LayoutZone != "" {
		validZones := map[string]bool{
			"top":    true,
			"side":   true,
			"middle": true,
		}
		if !validZones[req.LayoutZone] {
			return nil, fmt.Errorf("invalid layout_zone: must be 'top', 'side', or 'middle'")
		}
	}

	// Update fields
	updates := map[string]interface{}{}
	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Description != "" {
		updates["description"] = req.Description
	}
	if req.LayoutZone != "" {
		updates["layout_zone"] = req.LayoutZone
	}
	updates["order_index"] = req.OrderIndex
	updates["enabled"] = req.Enabled

	// Convert required permissions to JSON
	if req.RequiredPermissions != nil {
		if permJSON, err := json.Marshal(req.RequiredPermissions); err == nil {
			updates["required_permissions"] = string(permJSON)
		}
	}

	// Convert config to JSON if provided
	if req.Config != nil {
		if configJSON, err := json.Marshal(req.Config); err == nil {
			updates["config"] = string(configJSON)
		}
	}

	if err := db.Model(&card).Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("failed to update card definition: %w", err)
	}

	return &card, nil
}

// GetAllCardDefinitions returns all available card definitions
func (s *DashboardService) GetAllCardDefinitions(
	db *gorm.DB,
	tenantID string,
) ([]models.DashboardCardDefinition, error) {
	var cards []models.DashboardCardDefinition
	if err := db.
		Where("tenant_id = ?", tenantID).
		Order("layout_zone ASC, order_index ASC").
		Find(&cards).Error; err != nil {
		return nil, fmt.Errorf("failed to query card definitions: %w", err)
	}
	return cards, nil
}

// CreateCardDefinition creates a new dashboard card definition
func (s *DashboardService) CreateCardDefinition(
	db *gorm.DB,
	tenantID string,
	req models.CreateCardDefinitionRequest,
) (*models.DashboardCardDefinition, error) {
	// Validate layout zone
	validZones := map[string]bool{
		"top":    true,
		"side":   true,
		"middle": true,
	}
	if !validZones[req.LayoutZone] {
		return nil, fmt.Errorf("invalid layout_zone: must be 'top', 'side', or 'middle'")
	}

	// Validate card type
	validTypes := map[string]bool{
		"metric":      true,
		"chart":       true,
		"table":       true,
		"escalations": true,
	}
	if !validTypes[req.CardType] {
		return nil, fmt.Errorf("invalid card_type: must be 'metric', 'chart', 'table', or 'escalations'")
	}

	// If adding to top zone, check we don't exceed 3 cards
	if req.LayoutZone == "top" {
		var count int64
		if err := db.
			Model(&models.DashboardCardDefinition{}).
			Where("tenant_id = ? AND layout_zone = ?", tenantID, "top").
			Count(&count).Error; err != nil {
			return nil, fmt.Errorf("failed to check top zone capacity: %w", err)
		}
		if count >= 3 {
			return nil, fmt.Errorf("top zone is full: maximum 3 cards allowed")
		}
	}

	// Generate unique card ID (slug)
	cardID := generateCardID(req.Title)

	// Check for uniqueness (ignore "not found" error - that's expected if card doesn't exist)
	var existing models.DashboardCardDefinition
	err := db.
		Where("tenant_id = ? AND card_id = ?", tenantID, cardID).
		First(&existing).Error

	if err != nil && err != gorm.ErrRecordNotFound {
		// Real error occurred (not just "no record found")
		return nil, fmt.Errorf("failed to check card uniqueness: %w", err)
	}

	if err == nil {
		// Card already exists, generate unique ID
		cardID = fmt.Sprintf("%s_%d", cardID, time.Now().Unix())
	}

	// Convert config map to JSON string
	configJSON := "{}"
	if req.Config != nil {
		if b, err := json.Marshal(req.Config); err == nil {
			configJSON = string(b)
		}
	}

	// Convert required permissions to JSON array
	permissionsJSON := "[]"
	if req.RequiredPermissions != nil && len(req.RequiredPermissions) > 0 {
		if b, err := json.Marshal(req.RequiredPermissions); err == nil {
			permissionsJSON = string(b)
		}
	}

	// Create the card definition
	card := models.DashboardCardDefinition{
		TenantBaseModel:     models.TenantBaseModel{TenantID: tenantID},
		CardID:              cardID,
		Title:               req.Title,
		Description:         req.Description,
		CardType:            req.CardType,
		LayoutZone:          req.LayoutZone,
		OrderIndex:          req.OrderIndex,
		Config:              configJSON,
		RequiredPermissions: permissionsJSON,
		Enabled:             true,
	}

	if err := db.Create(&card).Error; err != nil {
		return nil, fmt.Errorf("failed to create card definition: %w", err)
	}

	return &card, nil
}

// generateCardID generates a URL-safe card ID from a title
func generateCardID(title string) string {
	// Convert to lowercase and replace spaces with underscores
	id := strings.ToLower(title)
	id = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		if r == ' ' {
			return '_'
		}
		return -1
	}, id)
	// Remove consecutive underscores
	for strings.Contains(id, "__") {
		id = strings.ReplaceAll(id, "__", "_")
	}
	return strings.Trim(id, "_")
}
