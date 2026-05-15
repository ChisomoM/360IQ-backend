package db

import (
	"backend/models"
	"encoding/json"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// SeedDashboardCards seeds default dashboard card definitions with permission-based access control
// The system is now permission-centric: users see cards based on their individual permissions,
// not department/role rules
func SeedDashboardCards(db *gorm.DB, tenantID string, logger *zap.SugaredLogger) error {
	logger.Info("Seeding dashboard cards (permission-based)...")

	// Define card definitions with required permissions
	cardDefinitions := []models.DashboardCardDefinition{
		{
			TenantBaseModel:     models.TenantBaseModel{TenantID: tenantID},
			CardID:              "escalations",
			Title:               "Escalations & Overdue Items",
			Description:         "Documents with pending approvals exceeding SLA thresholds",
			CardType:            "escalations",
			LayoutZone:          "side",
			OrderIndex:          0,
			RequiredPermissions: marshalPermissions([]string{"view_escalations"}),
			Config: `{
				"threshold_days": 7,
				"escalation_types": ["pending_approval", "missing_attachment"]
			}`,
			Enabled: true,
		},
		{
			TenantBaseModel:     models.TenantBaseModel{TenantID: tenantID},
			CardID:              "approval_metrics",
			Title:               "Approval Metrics",
			Description:         "Key performance indicators for document approvals",
			CardType:            "metric",
			LayoutZone:          "top",
			OrderIndex:          0,
			RequiredPermissions: marshalPermissions([]string{"view_analytics"}),
			Config: `{
				"metrics": ["total_approvals", "approved_count", "rejected_count", "pending_count", "average_days"]
			}`,
			Enabled: true,
		},
		{
			TenantBaseModel:     models.TenantBaseModel{TenantID: tenantID},
			CardID:              "bottleneck_analysis",
			Title:               "Bottleneck Analysis",
			Description:         "Identifies which workflow stages cause the most delays",
			CardType:            "bottleneck",
			LayoutZone:          "middle",
			OrderIndex:          0,
			RequiredPermissions: marshalPermissions([]string{"view_analytics"}),
			Config: `{
				"chart_type": "horizontal_bar",
				"metric": "average_days_held"
			}`,
			Enabled: true,
		},
	}

	// Seed card definitions (idempotent)
	for _, cardDef := range cardDefinitions {
		var existing models.DashboardCardDefinition
		err := db.Where("tenant_id = ? AND card_id = ?", tenantID, cardDef.CardID).
			First(&existing).Error

		if err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&cardDef).Error; err != nil {
					logger.Errorf("Failed to seed card definition %s: %v", cardDef.CardID, err)
					return err
				}
				logger.Infof("Seeded card definition: %s", cardDef.CardID)
			} else {
				logger.Errorf("Failed to query card definition %s: %v", cardDef.CardID, err)
				return err
			}
		} else {
			logger.Debugf("Card definition already exists: %s", cardDef.CardID)
		}
	}

	logger.Infof("Dashboard card seeding completed")
	return nil
}

// marshalPermissions converts a slice of permission strings to JSON
func marshalPermissions(perms []string) string {
	if len(perms) == 0 {
		return "[]"
	}
	jsonBytes, err := json.Marshal(perms)
	if err != nil {
		// If marshaling fails, return empty array
		return "[]"
	}
	return string(jsonBytes)
}
