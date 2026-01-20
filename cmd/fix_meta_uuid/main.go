package main

import (
	config "backend/pkg"
	"fmt"
	"log"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Connect to Meta DB
	db, err := gorm.Open(postgres.Open(cfg.MetaDBURL), &gorm.Config{})
	if err != nil {
		log.Fatalf("Failed to connect to meta DB: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("Failed to get sql DB: %v", err)
	}
	defer sqlDB.Close()

	fmt.Println("Connected to Meta DB. Starting migration...")

	// Enable pgcrypto
	if err := db.Exec(`CREATE EXTENSION IF NOT EXISTS "pgcrypto";`).Error; err != nil {
		log.Fatalf("Failed to enable pgcrypto: %v", err)
	}

	// Migrate tenants
	fmt.Println("Migrating tenants table...")
	if err := migrateTable(db, "tenants"); err != nil {
		log.Fatalf("Failed to migrate tenants: %v", err)
	}

	// Migrate super_admins
	fmt.Println("Migrating super_admins table...")
	if err := migrateTable(db, "super_admins"); err != nil {
		log.Fatalf("Failed to migrate super_admins: %v", err)
	}

	fmt.Println("Migration completed successfully!")
}

func migrateTable(db *gorm.DB, tableName string) error {
	// Check if id is already uuid
	var dataType string
	err := db.Raw(`
		SELECT data_type 
		FROM information_schema.columns 
		WHERE table_name = ? AND column_name = 'id'
	`, tableName).Scan(&dataType).Error

	if err != nil {
		return fmt.Errorf("failed to check column type: %v", err)
	}
	
	if dataType == "" {
		fmt.Printf("Table %s does not exist or has no id column. Skipping.\n", tableName)
		return nil
	}

	if dataType == "uuid" {
		fmt.Printf("Table %s already has UUID id. Skipping.\n", tableName)
		return nil
	}

	fmt.Printf("Converting %s.id from %s to uuid...\n", tableName, dataType)

	queries := []string{
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS new_id uuid DEFAULT gen_random_uuid();`, tableName),
		fmt.Sprintf(`UPDATE %s SET new_id = gen_random_uuid() WHERE new_id IS NULL;`, tableName),
		fmt.Sprintf(`ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s_pkey;`, tableName, tableName),
		fmt.Sprintf(`ALTER TABLE %s DROP COLUMN id;`, tableName),
		fmt.Sprintf(`ALTER TABLE %s RENAME COLUMN new_id TO id;`, tableName),
		fmt.Sprintf(`ALTER TABLE %s ADD PRIMARY KEY (id);`, tableName),
	}

	for _, q := range queries {
		fmt.Println("Executing:", q)
		if err := db.Exec(q).Error; err != nil {
			return fmt.Errorf("failed to execute query %q: %v", q, err)
		}
	}

	return nil
}
