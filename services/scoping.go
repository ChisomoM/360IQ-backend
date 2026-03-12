package services

import (
	"backend/models"
	"encoding/json"

	"gorm.io/gorm"
)

// ApplyRegionalFilter restricts a query based on the actor's level and assigned regions
// Works for any model that has 'district' or 'province' fields
func ApplyRegionalFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	if actor.Role.Level == "global" {
		return query
	}

	var regions []string
	if err := json.Unmarshal([]byte(actor.AssignedRegions), &regions); err != nil || len(regions) == 0 {
		// If no regions assigned but role is restricted, they see nothing by default
		return query.Where("1 = 0")
	}

	if actor.Role.Level == "district" {
		return query.Where("district IN ?", regions)
	}

	if actor.Role.Level == "provincial" {
		return query.Where("province IN ?", regions)
	}

	return query
}

// ApplyDepartmentFilter restricts a query to only records belonging to the user's department
// if the user is not a global/meta admin.
func ApplyDepartmentFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	// Global levels see everything within the tenant
	if actor.Role.Level == "global" {
		return query
	}

	// Restricted users only see their department's data
	if actor.DepartmentID != nil {
		return query.Where("department_id = ?", actor.DepartmentID)
	}

	// If they have no department assigned but aren't global, they shouldn't see anything
	return query.Where("1 = 0")
}
