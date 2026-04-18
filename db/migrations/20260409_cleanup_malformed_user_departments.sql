-- Cleanup migration: Drop malformed user_departments table (missing id column)
-- This will be recreated by GORM AutoMigrate with the correct schema including id UUID PRIMARY KEY

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'user_departments') THEN
        DROP TABLE IF EXISTS user_departments CASCADE;
    END IF;
END $$;
