package tenantmove

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
)

type colKind int

const (
	kindOther colKind = iota
	kindString
	kindUUID
	kindJSON
)

type column struct {
	Table, Name string
	Kind        colKind
}

func (c column) key() string { return c.Table + "." + c.Name }

type foreignKey struct {
	Name, Table, Cols, RefTable, RefCols, Def string
}

type uniqueIndex struct {
	Name, Table, Cols, Pred string
	HasExpr                 bool
}

type catalogue struct {
	columns []column
	covered []column
	fks     []foreignKey // the ones that involve a covered column or tenants.id
	uniques []uniqueIndex
	tables  map[string]bool
}

// isTenantColumn says whether a column name holds a tenant id by convention.
func isTenantColumn(name string) bool {
	return name == "tenant_id" || strings.HasSuffix(name, "_tenant_id")
}

func loadCatalogue(tx *gorm.DB) (*catalogue, error) {
	var cols []struct {
		TableName, ColumnName, TypeName, Category string
	}
	if err := tx.Raw(`SELECT cl.relname AS table_name, a.attname AS column_name, t.typname AS type_name, t.typcategory::text AS category
FROM pg_attribute a
JOIN pg_class cl ON cl.oid = a.attrelid
JOIN pg_namespace n ON n.oid = cl.relnamespace
JOIN pg_type t ON t.oid = a.atttypid
WHERE n.nspname = current_schema() AND cl.relkind IN ('r', 'p') AND NOT cl.relispartition
	AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY cl.relname, a.attnum`).Scan(&cols).Error; err != nil {
		return nil, fmt.Errorf("read columns: %w", err)
	}
	var fks []foreignKey
	if err := tx.Raw(`SELECT con.conname AS name, cl.relname AS "table", fcl.relname AS ref_table,
	(SELECT string_agg(a.attname::text, ',' ORDER BY k.ord) FROM unnest(con.conkey) WITH ORDINALITY AS k(num, ord)
		JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.num) AS cols,
	(SELECT string_agg(a.attname::text, ',' ORDER BY k.ord) FROM unnest(con.confkey) WITH ORDINALITY AS k(num, ord)
		JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.num) AS ref_cols,
	pg_get_constraintdef(con.oid) AS def
FROM pg_constraint con
JOIN pg_class cl ON cl.oid = con.conrelid
JOIN pg_class fcl ON fcl.oid = con.confrelid
JOIN pg_namespace n ON n.oid = cl.relnamespace
WHERE con.contype = 'f' AND n.nspname = current_schema()
ORDER BY cl.relname, con.conname`).Scan(&fks).Error; err != nil {
		return nil, fmt.Errorf("read foreign keys: %w", err)
	}
	var uniques []uniqueIndex
	if err := tx.Raw(`SELECT ic.relname AS name, cl.relname AS "table",
	COALESCE((SELECT string_agg(a.attname::text, ',' ORDER BY k.ord) FROM unnest(i.indkey::int2[]) WITH ORDINALITY AS k(num, ord)
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.num WHERE k.ord <= i.indnkeyatts), '') AS cols,
	(0 = ANY (i.indkey::int2[])) AS has_expr,
	COALESCE(pg_get_expr(i.indpred, i.indrelid), '') AS pred
FROM pg_index i
JOIN pg_class ic ON ic.oid = i.indexrelid
JOIN pg_class cl ON cl.oid = i.indrelid
JOIN pg_namespace n ON n.oid = cl.relnamespace
WHERE i.indisunique AND n.nspname = current_schema()
ORDER BY cl.relname, ic.relname`).Scan(&uniques).Error; err != nil {
		return nil, fmt.Errorf("read unique indexes: %w", err)
	}

	cat := &catalogue{tables: map[string]bool{}, uniques: uniques}
	for _, c := range cols {
		k := kindOther
		switch {
		case c.TypeName == "uuid":
			k = kindUUID
		case c.TypeName == "json" || c.TypeName == "jsonb":
			k = kindJSON
		case c.Category == "S":
			k = kindString
		}
		cat.columns = append(cat.columns, column{Table: c.TableName, Name: c.ColumnName, Kind: k})
		cat.tables[c.TableName] = true
	}

	covered := map[string]bool{}
	for _, c := range cat.columns {
		if c.Table != "tenants" && isTenantColumn(c.Name) && (c.Kind == kindString || c.Kind == kindUUID) {
			covered[c.key()] = true
		}
	}
	// columns with a single-column foreign key to tenants(id)
	for _, fk := range fks {
		if fk.RefTable == "tenants" && fk.RefCols == "id" && !strings.Contains(fk.Cols, ",") && fk.Table != "tenants" {
			covered[fk.Table+"."+fk.Cols] = true
		}
	}
	for _, c := range cat.columns {
		if covered[c.key()] {
			cat.covered = append(cat.covered, c)
		}
	}
	for _, fk := range fks {
		touches := fk.RefTable == "tenants" && hasCol(fk.RefCols, "id")
		for _, c := range strings.Split(fk.Cols, ",") {
			touches = touches || covered[fk.Table+"."+c]
		}
		for _, c := range strings.Split(fk.RefCols, ",") {
			touches = touches || covered[fk.RefTable+"."+c]
		}
		if touches {
			cat.fks = append(cat.fks, fk)
		}
	}
	return cat, nil
}

func hasCol(list, col string) bool {
	for _, c := range strings.Split(list, ",") {
		if c == col {
			return true
		}
	}
	return false
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// nullable returns nil for an empty string so it binds as SQL NULL.
func nullable(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// inspect fills rep from the database. It only reads.
func inspect(tx *gorm.DB, rep *Report) (*catalogue, error) {
	cat, err := loadCatalogue(tx)
	if err != nil {
		return nil, err
	}
	old, newID := rep.OldID, rep.NewID

	// the tenant record
	rep.RecordID, rep.RecordMatchedBy, rep.NewRecordExists = "", "", false
	if cat.tables["tenants"] {
		var matches []struct {
			ID   string
			ByID bool
		}
		if err := tx.Raw(`SELECT id::text AS id, (id::text = ?) AS by_id FROM tenants
			WHERE deleted_at IS NULL AND (id::text = ? OR LOWER(name) = LOWER(?))`, old, old, old).Scan(&matches).Error; err != nil {
			return nil, fmt.Errorf("find tenant record: %w", err)
		}
		if len(matches) > 1 {
			rep.Problems = append(rep.Problems, ErrAmbiguous.Error())
			return nil, ErrAmbiguous
		}
		var n int64
		if err := tx.Raw(`SELECT COUNT(*) FROM tenants WHERE id::text = ?`, newID).Scan(&n).Error; err != nil {
			return nil, err
		}
		rep.NewRecordExists = n > 0
		if len(matches) == 1 {
			rep.RecordMatchedBy = "name"
			if matches[0].ByID {
				rep.RecordMatchedBy = "id"
			}
			if matches[0].ID != newID {
				rep.RecordID = matches[0].ID
			}
		}
		if len(matches) == 0 && !rep.NewRecordExists {
			rep.Notes = append(rep.Notes, "No tenant record (tenants table) matches the old id by id or name. The application looks the tenant up there on every request, so it will not find the tenant under the new id either. Create the record before starting the application.")
		}
	}
	rec := rep.RecordID

	// tenant columns
	rep.Columns, rep.OldRows, rep.RecordRows, rep.NewRows = nil, 0, 0, 0
	for _, c := range cat.covered {
		var r struct{ Old, Rec, New int64 }
		q := fmt.Sprintf(`SELECT COUNT(*) FILTER (WHERE %[1]s::text = ?) AS old,
			COUNT(*) FILTER (WHERE %[1]s::text = ?) AS rec,
			COUNT(*) FILTER (WHERE %[1]s::text = ?) AS new FROM %[2]s`, quoteIdent(c.Name), quoteIdent(c.Table))
		if err := tx.Raw(q, old, nullable(rec), newID).Scan(&r).Error; err != nil {
			return nil, fmt.Errorf("count %s: %w", c.key(), err)
		}
		rep.Columns = append(rep.Columns, ColumnCount{Table: c.Table, Column: c.Name, Old: r.Old, Record: r.Rec, New: r.New})
		rep.OldRows += r.Old
		rep.RecordRows += r.Rec
		rep.NewRows += r.New
	}
	rep.ForeignKeys = nil
	for _, fk := range cat.fks {
		rep.ForeignKeys = append(rep.ForeignKeys, fk.Table+"."+fk.Name)
	}

	// background jobs
	rep.RiverJobs = 0
	if cat.tables["river_job"] {
		if err := tx.Raw(`SELECT COUNT(*) FROM river_job WHERE args->>'tenant_id' = ? OR args->>'tenant_id' = ?`, old, nullable(rec)).Scan(&rep.RiverJobs).Error; err != nil {
			return nil, fmt.Errorf("count river jobs: %w", err)
		}
	}

	// onboarding records under both ids
	rep.OnboardingDuplicate = false
	dupHandled := false
	if rec != "" && cat.tables["onboarding_requests"] {
		var o struct{ OldRows, RecRows, RecPre int64 }
		if err := tx.Raw(`SELECT COUNT(*) FILTER (WHERE tenant_id = ?) AS old_rows,
			COUNT(*) FILTER (WHERE tenant_id = ?) AS rec_rows,
			COUNT(*) FILTER (WHERE tenant_id = ? AND registration_number = ?) AS rec_pre FROM onboarding_requests`,
			old, rec, rec, PreOnboarding).Scan(&o).Error; err != nil {
			return nil, fmt.Errorf("check onboarding records: %w", err)
		}
		if o.OldRows > 0 && o.RecRows > 0 {
			var docs int64
			if cat.tables["onboarding_documents"] {
				if err := tx.Raw(`SELECT COUNT(*) FROM onboarding_documents d JOIN onboarding_requests r ON r.id = d.onboarding_request_id
					WHERE r.tenant_id = ?`, rec).Scan(&docs).Error; err != nil {
					return nil, err
				}
			}
			if o.RecPre == o.RecRows && docs == 0 {
				rep.OnboardingDuplicate = true
				dupHandled = true
			}
		}
	}

	// unique indexes that rows under both ids would break
	rep.Collisions = nil
	if rec != "" {
		recRows := map[string]bool{}
		for _, c := range rep.Columns {
			if c.Old > 0 && c.Record > 0 {
				recRows[c.Table+"."+c.Column] = true
			}
		}
		for _, u := range cat.uniques {
			if u.Table == "onboarding_requests" && dupHandled {
				continue
			}
			tc := ""
			var others []string
			for _, c := range strings.Split(u.Cols, ",") {
				if tc == "" && recRows[u.Table+"."+c] {
					tc = c
				} else if c != "" {
					others = append(others, quoteIdent(c))
				}
			}
			if tc == "" {
				continue
			}
			if u.HasExpr {
				rep.Notes = append(rep.Notes, fmt.Sprintf("Unique index %s on %s uses an expression and was not checked in advance; a clash there makes the apply roll back.", u.Name, u.Table))
				continue
			}
			q := fmt.Sprintf(`SELECT COUNT(*) FROM (SELECT 1 FROM %s WHERE %s::text IN (?, ?)`, quoteIdent(u.Table), quoteIdent(tc))
			if u.Pred != "" {
				q += " AND (" + u.Pred + ")"
			}
			if len(others) > 0 {
				q += " GROUP BY " + strings.Join(others, ", ")
			}
			q += " HAVING COUNT(*) > 1) x"
			var n int64
			if err := tx.Raw(q, old, rec).Scan(&n).Error; err != nil {
				return nil, fmt.Errorf("check unique index %s: %w", u.Name, err)
			}
			if n > 0 {
				rep.Collisions = append(rep.Collisions, fmt.Sprintf("%s (%s): %d clashes between the old id and the tenant record id", u.Name, u.Table, n))
			}
		}
	}
	if err := scanFindings(tx, cat, rep); err != nil {
		return nil, err
	}

	// open sessions by other roles (the application)
	if err := tx.Raw(`SELECT COUNT(*) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND usename <> current_user`).Scan(&rep.OtherSessions).Error; err != nil {
		return nil, fmt.Errorf("count sessions: %w", err)
	}
	return cat, nil
}

// scanFindings looks through every other text, JSON and uuid column for values
// that may refer to the old tenant, and for any use of the new id.
func scanFindings(tx *gorm.DB, cat *catalogue, rep *Report) error {
	rep.Findings, rep.NewIDUsage = nil, nil
	covered := map[string]bool{}
	for _, c := range cat.covered {
		covered[c.key()] = true
	}
	covered["tenants.id"] = true       // checked through NewRecordExists
	covered["river_job.args"] = true   // updated on apply
	covered["river_job.errors"] = true // job errors, not tenant data

	old, rec, newID := rep.OldID, rep.RecordID, rep.NewID
	seg := "/" + old + "/"
	bucketSeg := ""
	if rep.OldBucket != "" && rep.OldBucket != old {
		bucketSeg = "/" + rep.OldBucket + "/"
	}
	qOld, _ := json.Marshal(old)
	qRec := ""
	if rec != "" {
		b, _ := json.Marshal(rec)
		qRec = string(b)
	}
	args := map[string]interface{}{
		"old": old, "rec": nullable(rec), "seg": seg, "bseg": nullable(bucketSeg),
		"qold": string(qOld), "qrec": nullable(qRec), "new": newID,
	}

	byTable := map[string][]column{}
	var tables []string
	for _, c := range cat.columns {
		if covered[c.key()] || c.Kind == kindOther {
			continue
		}
		if _, ok := byTable[c.Table]; !ok {
			tables = append(tables, c.Table)
		}
		byTable[c.Table] = append(byTable[c.Table], c)
	}
	sort.Strings(tables)

	type probe struct {
		col   column
		what  string
		isNew bool
	}
	for _, t := range tables {
		var exprs []string
		var probes []probe
		add := func(c column, what, cond string, isNew bool) {
			exprs = append(exprs, "COUNT(*) FILTER (WHERE "+cond+")")
			probes = append(probes, probe{c, what, isNew})
		}
		for _, c := range byTable[t] {
			q := quoteIdent(c.Name)
			switch c.Kind {
			case kindString, kindJSON:
				if c.Kind == kindString {
					add(c, "equals the old id", q+" = @old OR "+q+" = @rec", false)
				} else {
					q += "::text"
				}
				add(c, "has the old id quoted (JSON)", "strpos("+q+", @qold) > 0 OR strpos("+q+", @qrec) > 0", false)
				add(c, fmt.Sprintf("contains %q (old id as a path segment)", seg), "strpos("+q+", @seg) > 0", false)
				if bucketSeg != "" {
					add(c, fmt.Sprintf("contains %q (old bucket)", bucketSeg), "strpos("+q+", @bseg) > 0", false)
				}
				add(c, "contains the new id", "strpos("+q+", @new) > 0", true)
			case kindUUID:
				if rec != "" {
					add(c, "equals the tenant record id", q+" = CAST(@rec AS uuid)", false)
				}
				add(c, "equals the new id", q+" = CAST(@new AS uuid)", true)
			}
		}
		if len(exprs) == 0 {
			continue
		}
		rows, err := tx.Raw("SELECT "+strings.Join(exprs, ", ")+" FROM "+quoteIdent(t), args).Rows()
		if err != nil {
			return fmt.Errorf("scan %s: %w", t, err)
		}
		counts := make([]int64, len(exprs))
		ptrs := make([]interface{}, len(exprs))
		for i := range counts {
			ptrs[i] = &counts[i]
		}
		if rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return fmt.Errorf("scan %s: %w", t, err)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("scan %s: %w", t, err)
		}
		rows.Close()
		for i, p := range probes {
			if counts[i] == 0 {
				continue
			}
			f := Finding{Table: t, Column: p.col.Name, What: p.what, Rows: counts[i]}
			if p.isNew {
				rep.NewIDUsage = append(rep.NewIDUsage, f)
			} else {
				rep.Findings = append(rep.Findings, f)
			}
		}
	}
	return nil
}

// applyDB makes every database change. It runs inside one transaction.
func applyDB(tx *gorm.DB, rep *Report, beforeCommit func(*gorm.DB) error) error {
	if err := tx.Exec("SET LOCAL lock_timeout = '15s'").Error; err != nil {
		return err
	}
	// Check again inside the transaction: the plan must still hold.
	check := *rep
	check.Problems, check.Notes = nil, nil
	cat, err := inspect(tx, &check)
	if err != nil {
		return err
	}
	check.Files = rep.Files
	if err := decide(&check); err != nil {
		return err
	}
	if check.State != StateReady || check.RecordID != rep.RecordID || check.OldRows != rep.OldRows || check.RecordRows != rep.RecordRows {
		return errors.New("the data changed since it was counted; is the application still running?")
	}
	old, rec, newID := rep.OldID, rep.RecordID, rep.NewID

	for _, fk := range cat.fks {
		if err := tx.Exec(fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", quoteIdent(fk.Table), quoteIdent(fk.Name))).Error; err != nil {
			return fmt.Errorf("drop foreign key %s: %w", fk.Name, err)
		}
	}
	if check.OnboardingDuplicate {
		if err := tx.Exec(`DELETE FROM onboarding_requests WHERE tenant_id = ? AND registration_number = ?`, rec, PreOnboarding).Error; err != nil {
			return fmt.Errorf("remove duplicate onboarding record: %w", err)
		}
	}
	if rec != "" {
		res := tx.Exec(`UPDATE tenants SET id = CAST(? AS uuid) WHERE id = CAST(? AS uuid)`, newID, rec)
		if res.Error != nil {
			return fmt.Errorf("update tenant record: %w", res.Error)
		}
		if res.RowsAffected != 1 {
			return fmt.Errorf("update tenant record: %d rows changed, want 1", res.RowsAffected)
		}
	}
	for i, c := range cat.covered {
		set := "?"
		if c.Kind == kindUUID {
			set = "CAST(? AS uuid)"
		}
		q := fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s::text = ? OR %s::text = ?",
			quoteIdent(c.Table), quoteIdent(c.Name), set, quoteIdent(c.Name), quoteIdent(c.Name))
		res := tx.Exec(q, newID, old, nullable(rec))
		if res.Error != nil {
			return fmt.Errorf("update %s: %w", c.key(), res.Error)
		}
		if i < len(rep.Columns) && rep.Columns[i].Table == c.Table && rep.Columns[i].Column == c.Name {
			rep.Columns[i].Moved = res.RowsAffected
		}
	}
	if cat.tables["river_job"] {
		res := tx.Exec(`UPDATE river_job SET args = jsonb_set(args, '{tenant_id}', to_jsonb(CAST(? AS text)))
			WHERE args->>'tenant_id' = ? OR args->>'tenant_id' = ?`, newID, old, nullable(rec))
		if res.Error != nil {
			return fmt.Errorf("update river jobs: %w", res.Error)
		}
		rep.RiverJobsMoved = res.RowsAffected
	}
	for _, fk := range cat.fks {
		if err := tx.Exec(fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s", quoteIdent(fk.Table), quoteIdent(fk.Name), fk.Def)).Error; err != nil {
			return fmt.Errorf("add foreign key %s back: %w", fk.Name, err)
		}
	}

	// Count once more: nothing may still carry the old id or the record id.
	var left int64
	for _, c := range cat.covered {
		var n int64
		q := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s::text = ? OR %s::text = ?", quoteIdent(c.Table), quoteIdent(c.Name), quoteIdent(c.Name))
		if err := tx.Raw(q, old, nullable(rec)).Scan(&n).Error; err != nil {
			return err
		}
		left += n
	}
	if rec != "" {
		var n int64
		if err := tx.Raw(`SELECT COUNT(*) FROM tenants WHERE id::text = ?`, rec).Scan(&n).Error; err != nil {
			return err
		}
		left += n
	}
	if left > 0 {
		return fmt.Errorf("%w: %d", ErrVerify, left)
	}
	if beforeCommit != nil {
		if err := beforeCommit(tx); err != nil {
			return err
		}
	}
	return nil
}
