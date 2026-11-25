package db

import "gorm.io/gorm"

// schema_markers records one-time work (a backfill, a first grant of permissions) so
// it is never repeated. The table is created by the migrations only: the application
// role that serves requests cannot create tables.
const createMarkersSQL = `CREATE TABLE IF NOT EXISTS schema_markers (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`

// ensureMarkersTable is called by the migrations.
func ensureMarkersTable(db *gorm.DB) error { return db.Exec(createMarkersSQL).Error }

// hasMarker reports whether the named one-time work was done. A missing table is an error.
func hasMarker(db *gorm.DB, name string) (bool, error) {
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM schema_markers WHERE name = ?`, name).Scan(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func setMarker(db *gorm.DB, name string) error {
	return db.Exec(`INSERT INTO schema_markers (name) VALUES (?) ON CONFLICT DO NOTHING`, name).Error
}
