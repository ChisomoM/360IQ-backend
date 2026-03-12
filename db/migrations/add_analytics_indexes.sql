-- Migration: Add Analytics Performance Indexes
-- Description: Optimizes query performance for analytics reports
-- Date: 2026-02-16
-- Phase: UNIDIS Analytics Implementation - Phase 1

-- =====================================================
-- STUDENTS TABLE INDEXES
-- =====================================================

-- Index for enrollment trends (time-series queries)
CREATE INDEX IF NOT EXISTS idx_students_enrollment_date 
ON students(enrollment_date);

-- Index for status distribution queries
CREATE INDEX IF NOT EXISTS idx_students_enrollment_status 
ON students(enrollment_status);

-- Index for department filtering
CREATE INDEX IF NOT EXISTS idx_students_department_id 
ON students(department_id);

-- Composite index for department + status queries
CREATE INDEX IF NOT EXISTS idx_students_department_status 
ON students(department_id, enrollment_status);

-- =====================================================
-- APPLICATIONS TABLE INDEXES
-- =====================================================

-- Index for application volume trends
CREATE INDEX IF NOT EXISTS idx_applications_created_at 
ON applications(created_at);

-- Index for status filtering
CREATE INDEX IF NOT EXISTS idx_applications_status 
ON applications(status);

-- Index for program filtering
CREATE INDEX IF NOT EXISTS idx_applications_programme 
ON applications(programme_of_study);

-- Index for reviewer performance queries
CREATE INDEX IF NOT EXISTS idx_applications_reviewed_by 
ON applications(reviewed_by);

-- Index for review date filtering
CREATE INDEX IF NOT EXISTS idx_applications_reviewed_at 
ON applications(reviewed_at);

-- Index for department filtering
CREATE INDEX IF NOT EXISTS idx_applications_department_id 
ON applications(department_id);

-- Composite index for status + reviewed_at (approval rate queries)
CREATE INDEX IF NOT EXISTS idx_applications_status_reviewed_at 
ON applications(status, reviewed_at) 
WHERE status IN ('approved', 'rejected');

-- Composite index for programme + status (program popularity)
CREATE INDEX IF NOT EXISTS idx_applications_programme_status 
ON applications(programme_of_study, status);

-- Composite index for department + created_at (time-series by department)
CREATE INDEX IF NOT EXISTS idx_applications_dept_created 
ON applications(department_id, created_at);

-- =====================================================
-- USERS TABLE INDEXES (for reviewer queries)
-- =====================================================

-- Index for joining with applications on reviewed_by
-- (users.id is already primary key, but explicit index helps)
CREATE INDEX IF NOT EXISTS idx_users_id_name 
ON users(id, first_name, last_name);

-- =====================================================
-- VERIFICATION QUERIES
-- =====================================================
-- Run these queries to verify indexes were created:
-- SELECT indexname, tablename FROM pg_indexes WHERE tablename IN ('students', 'applications', 'users') ORDER BY tablename, indexname;

-- =====================================================
-- ROLLBACK SCRIPT
-- =====================================================
-- To remove these indexes if needed:
-- DROP INDEX IF EXISTS idx_students_enrollment_date;
-- DROP INDEX IF EXISTS idx_students_enrollment_status;
-- DROP INDEX IF EXISTS idx_students_department_id;
-- DROP INDEX IF EXISTS idx_students_department_status;
-- DROP INDEX IF EXISTS idx_applications_created_at;
-- DROP INDEX IF EXISTS idx_applications_status;
-- DROP INDEX IF EXISTS idx_applications_programme;
-- DROP INDEX IF EXISTS idx_applications_reviewed_by;
-- DROP INDEX IF EXISTS idx_applications_reviewed_at;
-- DROP INDEX IF EXISTS idx_applications_department_id;
-- DROP INDEX IF EXISTS idx_applications_status_reviewed_at;
-- DROP INDEX IF EXISTS idx_applications_programme_status;
-- DROP INDEX IF EXISTS idx_applications_dept_created;
-- DROP INDEX IF EXISTS idx_users_id_name;
