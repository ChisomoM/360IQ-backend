package departments

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OptionalID is a nullable id in a patch: Set tells whether the field was sent.
type OptionalID struct {
	Set   bool
	Value *uuid.UUID
}

// DepartmentInput is a new department.
type DepartmentInput struct {
	Name         string
	Code         string
	Description  string
	ParentDeptID *uuid.UUID
	IsActive     *bool // nil means active
}

// DepartmentPatch holds the fields to change; nil or unset fields stay as they are.
type DepartmentPatch struct {
	Name         *string
	Code         *string
	Description  *string
	ParentDeptID OptionalID
	IsActive     *bool
}

// Page is a 1-based page of a list.
type Page struct {
	Page  int
	Limit int
}

func (p Page) norm() Page {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.Limit < 1 {
		p.Limit = 20
	}
	if p.Limit > 200 {
		p.Limit = 200
	}
	return p
}

func (p Page) offset() int { return (p.Page - 1) * p.Limit }

// exists reports ErrNotFound unless id is a department of the tenant.
func exists(db *gorm.DB, tenantID string, id uuid.UUID) error {
	var n int64
	if err := clean(db).Model(&models.Department{}).Where("tenant_id = ? AND id = ?", tenantID, id).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func codeTaken(db *gorm.DB, tenantID, code string, except uuid.UUID) (bool, error) {
	var n int64
	err := clean(db).Model(&models.Department{}).
		Where("tenant_id = ? AND code = ? AND id <> ?", tenantID, code, except).Count(&n).Error
	return n > 0, err
}

// checkParent makes sure parent is a department of the tenant and that making it
// the parent of self (uuid.Nil for a new department) does not close a loop.
func checkParent(db *gorm.DB, tenantID string, self, parent uuid.UUID) error {
	if parent == self {
		return invalid("a department cannot be its own parent")
	}
	cur := parent
	for i := 0; i < 100; i++ {
		var d models.Department
		if err := clean(db).Select("id", "parent_dept_id").Where("tenant_id = ? AND id = ?", tenantID, cur).First(&d).Error; err != nil {
			if notFound(err) == ErrNotFound {
				if cur == parent {
					return invalid("parent_dept_id is not a department of this organisation")
				}
				return nil
			}
			return err
		}
		if d.ParentDeptID == nil {
			return nil
		}
		if *d.ParentDeptID == self {
			return invalid("a department cannot be placed under one of its own sub-departments")
		}
		cur = *d.ParentDeptID
	}
	return invalid("the department hierarchy is too deep")
}

// CreateDepartment creates a department in the tenant.
func CreateDepartment(db *gorm.DB, tenantID string, in DepartmentInput) (*models.Department, error) {
	if tenantID == "" {
		return nil, invalid("tenant is required")
	}
	name, code := strings.TrimSpace(in.Name), strings.TrimSpace(in.Code)
	if name == "" {
		return nil, invalid("department name is required")
	}
	if code == "" {
		return nil, invalid("department code is required")
	}
	if in.ParentDeptID != nil && *in.ParentDeptID == uuid.Nil {
		in.ParentDeptID = nil
	}
	if in.ParentDeptID != nil {
		if err := checkParent(db, tenantID, uuid.Nil, *in.ParentDeptID); err != nil {
			return nil, err
		}
	}
	taken, err := codeTaken(db, tenantID, code, uuid.Nil)
	if err != nil {
		return nil, err
	}
	dup := conflict("department with code %s already exists in this tenant", code)
	if taken {
		return nil, dup
	}
	active := in.IsActive == nil || *in.IsActive
	d := models.Department{
		Name:         name,
		TenantID:     tenantID,
		Code:         code,
		Description:  strings.TrimSpace(in.Description),
		ParentDeptID: in.ParentDeptID,
		IsActive:     active,
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&d).Error; err != nil {
			return err
		}
		if !active {
			// is_active has a database default of true, which gorm uses for a
			// false value (and reads back into d), so false is written separately
			d.IsActive = false
			return tx.Model(&models.Department{}).Where("tenant_id = ? AND id = ?", tenantID, d.ID).Update("is_active", false).Error
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, dup
		}
		return nil, err
	}
	return &d, nil
}

// ListDepartments returns the tenant's departments by name.
func ListDepartments(db *gorm.DB, tenantID string) ([]models.Department, error) {
	out := []models.Department{}
	if err := clean(db).Where("tenant_id = ?", tenantID).Order("name asc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// GetDepartment returns one department of the tenant with its parent.
func GetDepartment(db *gorm.DB, tenantID string, id uuid.UUID) (*models.Department, error) {
	var d models.Department
	if err := clean(db).Preload("ParentDept").Where("tenant_id = ? AND id = ?", tenantID, id).First(&d).Error; err != nil {
		return nil, notFound(err)
	}
	return &d, nil
}

// UpdateDepartment changes the fields set in p. The tenant and id never change.
func UpdateDepartment(db *gorm.DB, tenantID string, id uuid.UUID, p DepartmentPatch) error {
	if err := exists(db, tenantID, id); err != nil {
		return err
	}
	upd := map[string]interface{}{}
	if p.Name != nil {
		s := strings.TrimSpace(*p.Name)
		if s == "" {
			return invalid("department name is required")
		}
		upd["name"] = s
	}
	if p.Code != nil {
		s := strings.TrimSpace(*p.Code)
		if s == "" {
			return invalid("department code is required")
		}
		taken, err := codeTaken(db, tenantID, s, id)
		if err != nil {
			return err
		}
		if taken {
			return conflict("department with code %s already exists in this tenant", s)
		}
		upd["code"] = s
	}
	if p.Description != nil {
		upd["description"] = strings.TrimSpace(*p.Description)
	}
	if p.IsActive != nil {
		upd["is_active"] = *p.IsActive
	}
	if p.ParentDeptID.Set {
		v := p.ParentDeptID.Value
		if v != nil && *v == uuid.Nil {
			v = nil
		}
		if v != nil {
			if err := checkParent(db, tenantID, id, *v); err != nil {
				return err
			}
		}
		upd["parent_dept_id"] = v
	}
	if len(upd) == 0 {
		return nil
	}
	err := clean(db).Model(&models.Department{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(upd).Error
	if isUniqueViolation(err) {
		return conflict("department with code %s already exists in this tenant", upd["code"])
	}
	return err
}

// DeleteDepartment soft-deletes a department of the tenant.
func DeleteDepartment(db *gorm.DB, tenantID string, id uuid.UUID) error {
	res := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&models.Department{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── Members ────────────────────────────────────────────────────────────────

const membersFrom = `FROM user_departments ud
	JOIN users u ON u.id = ud.user_id AND u.tenant_id = ud.tenant_id AND u.deleted_at IS NULL
	WHERE ud.tenant_id = ? AND ud.department_id = ? AND ud.deleted_at IS NULL`

// GetDepartmentUsers returns a page of the department's members, newest first.
func GetDepartmentUsers(db *gorm.DB, tenantID string, deptID uuid.UUID, pg Page) ([]DepartmentUser, int64, error) {
	pg = pg.norm()
	if err := exists(db, tenantID, deptID); err != nil {
		return nil, 0, err
	}
	q := clean(db)
	var total int64
	if err := q.Raw(`SELECT COUNT(*) `+membersFrom, tenantID, deptID).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []struct {
		ID          uuid.UUID
		FirstName   string
		LastName    string
		Email       string
		StaffNumber string
		IsDeptHead  bool
		JoinedAt    time.Time
		Role        string
		Permissions string
	}
	err := q.Raw(`SELECT u.id, u.first_name, u.last_name, u.email, u.staff_number,
			ud.is_dept_head, ud.created_at AS joined_at, u.role_slug AS role,
			COALESCE((SELECT json_agg(p.permission_code ORDER BY p.permission_code)
				FROM department_user_permissions p
				WHERE p.tenant_id = ud.tenant_id AND p.user_id = u.id AND p.department_id = ud.department_id AND p.deleted_at IS NULL), '[]')::text AS permissions
		`+membersFrom+`
		ORDER BY ud.created_at DESC, u.id
		OFFSET ? LIMIT ?`, tenantID, deptID, pg.offset(), pg.Limit).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]DepartmentUser, 0, len(rows))
	for _, r := range rows {
		u := DepartmentUser{ID: r.ID, FirstName: r.FirstName, LastName: r.LastName, Email: r.Email, StaffNumber: r.StaffNumber,
			IsDeptHead: r.IsDeptHead, JoinedAt: r.JoinedAt, Role: r.Role, AssignedPermissions: []string{}}
		if err := json.Unmarshal([]byte(r.Permissions), &u.AssignedPermissions); err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, nil
}

// GetStatistics returns the department's member and document figures.
func GetStatistics(db *gorm.DB, tenantID string, deptID uuid.UUID) (*Statistics, error) {
	if err := exists(db, tenantID, deptID); err != nil {
		return nil, err
	}
	q := clean(db)
	s := &Statistics{}
	if err := q.Raw(`SELECT COUNT(*) `+membersFrom, tenantID, deptID).Scan(&s.TotalMembers).Error; err != nil {
		return nil, err
	}
	if err := q.Raw(`SELECT COUNT(*) `+membersFrom+` AND ud.is_dept_head`, tenantID, deptID).Scan(&s.TotalHeads).Error; err != nil {
		return nil, err
	}
	if err := q.Model(&models.Document{}).Where("tenant_id = ? AND department_id = ?", tenantID, deptID).Count(&s.TotalDocuments).Error; err != nil {
		return nil, err
	}
	if err := q.Raw(`SELECT COUNT(DISTINCT d.id) FROM documents d
		JOIN document_workflows dw ON dw.document_id = d.id AND dw.tenant_id = d.tenant_id AND dw.deleted_at IS NULL
		WHERE d.tenant_id = ? AND d.department_id = ? AND d.deleted_at IS NULL AND dw.status = 'pending'`,
		tenantID, deptID).Scan(&s.DocumentsPendingApproval).Error; err != nil {
		return nil, err
	}
	var last sql.NullTime
	if err := q.Raw(`SELECT MAX(created_at) FROM documents WHERE tenant_id = ? AND department_id = ? AND deleted_at IS NULL`,
		tenantID, deptID).Row().Scan(&last); err != nil {
		return nil, err
	}
	if last.Valid {
		t := last.Time
		s.LastActivityAt = &t
	}
	return s, nil
}

// GetDepartmentDocuments returns a page of the department's documents, newest first.
func GetDepartmentDocuments(db *gorm.DB, tenantID string, deptID uuid.UUID, pg Page) ([]models.Document, int64, error) {
	pg = pg.norm()
	if err := exists(db, tenantID, deptID); err != nil {
		return nil, 0, err
	}
	q := clean(db).Model(&models.Document{}).Where("tenant_id = ? AND department_id = ?", tenantID, deptID)
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	out := []models.Document{}
	if err := q.Session(&gorm.Session{}).Order("created_at DESC").Offset(pg.offset()).Limit(pg.Limit).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// AssignUsers adds users of the tenant to the department. Users already in it
// are left as they are; users removed earlier are added back.
func AssignUsers(db *gorm.DB, tenantID string, deptID uuid.UUID, userIDs []uuid.UUID) error {
	ids := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for _, id := range userIDs {
		if id != uuid.Nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return invalid("at least one user ID is required")
	}
	if len(ids) > 500 {
		return invalid("at most 500 users can be assigned at once")
	}
	if err := exists(db, tenantID, deptID); err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&models.User{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).Count(&n).Error; err != nil {
			return err
		}
		if n != int64(len(ids)) {
			return invalid("one or more user IDs do not exist in this tenant")
		}
		var existing []models.UserDepartment
		if err := tx.Unscoped().Where("tenant_id = ? AND department_id = ? AND user_id IN ?", tenantID, deptID, ids).
			Find(&existing).Error; err != nil {
			return err
		}
		now := time.Now()
		have := map[uuid.UUID]bool{}
		for _, e := range existing {
			have[e.UserID] = true
			if e.DeletedAt.Valid {
				// the unique index covers removed rows too, so a removed member is restored
				if err := tx.Unscoped().Model(&models.UserDepartment{}).Where("id = ?", e.ID).Updates(map[string]interface{}{
					"deleted_at": nil, "is_dept_head": false, "created_at": now, "updated_at": now,
				}).Error; err != nil {
					return err
				}
			}
		}
		add := []models.UserDepartment{}
		for _, id := range ids {
			if !have[id] {
				add = append(add, models.UserDepartment{TenantID: tenantID, UserID: id, DepartmentID: deptID})
			}
		}
		if len(add) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&add).Error
	})
}

// membership loads the user's active assignment to the department.
func membership(tx *gorm.DB, tenantID string, deptID, userID uuid.UUID) (*models.UserDepartment, error) {
	var ud models.UserDepartment
	err := tx.Where("tenant_id = ? AND department_id = ? AND user_id = ?", tenantID, deptID, userID).First(&ud).Error
	if notFound(err) == ErrNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &ud, nil
}

// RemoveUser takes a user out of the department, with their department permissions.
func RemoveUser(db *gorm.DB, tenantID string, deptID, userID uuid.UUID) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		ud, err := membership(tx, tenantID, deptID, userID)
		if err != nil {
			return err
		}
		if err := tx.Delete(&models.UserDepartment{}, "id = ?", ud.ID).Error; err != nil {
			return err
		}
		return tx.Unscoped().Where("tenant_id = ? AND department_id = ? AND user_id = ?", tenantID, deptID, userID).
			Delete(&models.DepartmentUserPermission{}).Error
	})
}

// SetHead marks or unmarks a member as head of the department.
func SetHead(db *gorm.DB, tenantID string, deptID, userID uuid.UUID, isHead bool) error {
	return clean(db).Transaction(func(tx *gorm.DB) error {
		ud, err := membership(tx, tenantID, deptID, userID)
		if err != nil {
			return err
		}
		return tx.Model(&models.UserDepartment{}).Where("id = ?", ud.ID).Update("is_dept_head", isHead).Error
	})
}

// SetPermissions replaces a member's department-scoped permission codes.
func SetPermissions(db *gorm.DB, tenantID string, deptID, userID uuid.UUID, codes []string) error {
	list := []string{}
	seen := map[string]bool{}
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		if len(c) > 255 {
			return invalid("a permission code is too long (at most 255 characters)")
		}
		seen[c] = true
		list = append(list, c)
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		if _, err := membership(tx, tenantID, deptID, userID); err != nil {
			return err
		}
		// hard delete: the unique index also covers removed rows
		if err := tx.Unscoped().Where("tenant_id = ? AND department_id = ? AND user_id = ?", tenantID, deptID, userID).
			Delete(&models.DepartmentUserPermission{}).Error; err != nil {
			return err
		}
		if len(list) == 0 {
			return nil
		}
		rows := make([]models.DepartmentUserPermission, len(list))
		for i, c := range list {
			rows[i] = models.DepartmentUserPermission{TenantID: tenantID, UserID: userID, DepartmentID: deptID, PermissionCode: c}
		}
		return tx.Create(&rows).Error
	})
}

// SearchUsers finds users of the tenant by name or email. With a department,
// is_currently_assigned says whether each is in it; without, whether each is in any.
func SearchUsers(db *gorm.DB, tenantID string, deptID *uuid.UUID, text string, limit int) ([]UserSearchResult, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, invalid("Search query is required")
	}
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
	assigned := `EXISTS (SELECT 1 FROM user_departments ud WHERE ud.user_id = u.id AND ud.tenant_id = u.tenant_id AND ud.deleted_at IS NULL`
	args := []interface{}{}
	if deptID != nil {
		assigned += ` AND ud.department_id = ?`
		args = append(args, *deptID)
	}
	assigned += `)`
	args = append(args, tenantID, like, like, like, limit)
	out := []UserSearchResult{}
	err := clean(db).Raw(`SELECT u.id, u.first_name, u.last_name, u.email, u.staff_number, `+assigned+` AS is_currently_assigned
		FROM users u
		WHERE u.tenant_id = ? AND u.deleted_at IS NULL
		  AND (u.first_name ILIKE ? OR u.last_name ILIKE ? OR u.email ILIKE ?)
		ORDER BY u.first_name ASC, u.last_name ASC
		LIMIT ?`, args...).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}
