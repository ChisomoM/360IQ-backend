-- Migration: Add Additional Indexes for Shared DB
-- Description: Performance optimization indexes not covered in analytics indexes
-- Date: 2026-03-31
-- Phase: Shared DB Migration - Phase 7

-- =====================================================
-- FOREIGN KEY INDEXES (for FK columns not already indexed)
-- =====================================================

-- Users table FK indexes (role_id and department_id already covered in analytics)
-- Note: role_id and department_id are covered by composite indexes in analytics file

-- Departments table FK indexes
-- parent_dept_id (self-reference) - not covered in analytics
CREATE INDEX CONCURRENTLY idx_departments_parent_dept_id_tenant_id ON departments(parent_dept_id, tenant_id) WHERE deleted_at IS NULL;

-- head_of_dept_id - covered by analytics composite index

-- Documents table FK indexes
-- department_id - covered by analytics composite index
-- owner_id - covered by analytics composite index
-- created_by_id - covered by analytics composite index
-- last_modified_by_id - covered by analytics composite index
-- parent_document_id (self-reference) - not covered in analytics
CREATE INDEX CONCURRENTLY idx_documents_parent_document_id_tenant_id ON documents(parent_document_id, tenant_id) WHERE deleted_at IS NULL;
-- category_id - covered by analytics composite index

-- Document versions FK indexes
-- document_id - covered by analytics composite index

-- Document access logs FK indexes
-- document_id - covered by analytics composite index
-- user_id - covered by analytics composite index

-- Document workflows FK indexes
-- document_id - covered by analytics composite index
-- initiated_by_id - covered by analytics composite index

-- Workflow steps FK indexes
-- workflow_id - covered by analytics composite index
-- approver_role_id - not covered in analytics
CREATE INDEX CONCURRENTLY idx_workflow_steps_approver_role_id_tenant_id ON workflow_steps(approver_role_id, tenant_id) WHERE deleted_at IS NULL;
-- approver_user_id - covered by analytics composite index
-- approved_by_id - covered by analytics composite index

-- Approval requests FK indexes
-- requester_id - covered by analytics composite index

-- Approval histories FK indexes
-- request_id - covered by analytics composite index
-- actor_id - covered by analytics composite index

-- Audit logs FK indexes
-- user_id - covered by analytics composite index

-- Staff profiles FK indexes
-- user_id - covered by analytics composite index

-- Leave requests FK indexes
-- staff_id - covered by analytics composite index
-- supporting_doc_id - not covered in analytics
CREATE INDEX CONCURRENTLY idx_leave_requests_supporting_doc_id_tenant_id ON leave_requests(supporting_doc_id, tenant_id) WHERE deleted_at IS NULL;
-- approved_by_id - covered by analytics composite index

-- Payments FK indexes
-- user_id - covered by analytics composite index
-- proof_document_id - not covered in analytics
CREATE INDEX CONCURRENTLY idx_payments_proof_document_id_tenant_id ON payments(proof_document_id, tenant_id) WHERE deleted_at IS NULL;
-- verified_by_id - covered by analytics composite index

-- Signature requests FK indexes
-- document_id - covered by analytics composite index
-- signer_id - covered by analytics composite index
-- requested_by_id - covered by analytics composite index
-- signed_version_id - not covered in analytics
CREATE INDEX CONCURRENTLY idx_signature_requests_signed_version_id_tenant_id ON signature_requests(signed_version_id, tenant_id) WHERE deleted_at IS NULL;

-- Staff applications FK indexes
-- user_id - covered by analytics composite index

-- =====================================================
-- ADDITIONAL PERFORMANCE INDEXES
-- =====================================================

-- Index for document search by title and content (full-text search support)
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_documents_title_content_tenant_id ON documents USING gin(to_tsvector('english', title || ' ' || COALESCE(content, ''))) WHERE deleted_at IS NULL;

-- Index for workflow steps by status and due date
CREATE INDEX CONCURRENTLY idx_workflow_steps_status_due_date_tenant_id ON workflow_steps(status, due_date, tenant_id) WHERE deleted_at IS NULL;

-- Index for approval requests by status and priority
CREATE INDEX CONCURRENTLY idx_approval_requests_status_priority_tenant_id ON approval_requests(status, priority, tenant_id) WHERE deleted_at IS NULL;

-- Index for audit logs by action and timestamp
CREATE INDEX CONCURRENTLY idx_audit_logs_action_timestamp_tenant_id ON audit_logs(action, created_at, tenant_id);

-- Index for leave requests by status and dates
CREATE INDEX CONCURRENTLY idx_leave_requests_status_dates_tenant_id ON leave_requests(status, start_date, end_date, tenant_id) WHERE deleted_at IS NULL;

-- Index for payments by status and amount
CREATE INDEX CONCURRENTLY idx_payments_status_amount_tenant_id ON payments(status, amount, tenant_id) WHERE deleted_at IS NULL;

-- Index for signature requests by status
CREATE INDEX CONCURRENTLY idx_signature_requests_status_tenant_id ON signature_requests(status, tenant_id) WHERE deleted_at IS NULL;

-- =====================================================
-- PARTIAL INDEXES FOR COMMON QUERIES
-- =====================================================

-- Active documents (not deleted)
CREATE INDEX CONCURRENTLY idx_documents_active_tenant_id ON documents(tenant_id, id) WHERE deleted_at IS NULL;

-- Active users (not deleted)
CREATE INDEX CONCURRENTLY idx_users_active_tenant_id ON users(tenant_id, id) WHERE deleted_at IS NULL;

-- Active departments (not deleted)
CREATE INDEX CONCURRENTLY idx_departments_active_tenant_id ON departments(tenant_id, id) WHERE deleted_at IS NULL;

-- Pending workflow steps
CREATE INDEX CONCURRENTLY idx_workflow_steps_pending_tenant_id ON workflow_steps(tenant_id, id) WHERE status = 'pending' AND deleted_at IS NULL;

-- Pending approval requests
CREATE INDEX CONCURRENTLY idx_approval_requests_pending_tenant_id ON approval_requests(tenant_id, id) WHERE status = 'pending' AND deleted_at IS NULL;

-- Pending leave requests
CREATE INDEX CONCURRENTLY idx_leave_requests_pending_tenant_id ON leave_requests(tenant_id, id) WHERE status = 'pending' AND deleted_at IS NULL;

-- Unverified payments
CREATE INDEX CONCURRENTLY idx_payments_unverified_tenant_id ON payments(tenant_id, id) WHERE status = 'unverified' AND deleted_at IS NULL;

-- Unsigned signature requests
CREATE INDEX CONCURRENTLY idx_signature_requests_unsigned_tenant_id ON signature_requests(tenant_id, id) WHERE status = 'pending' AND deleted_at IS NULL;

-- =====================================================
-- VERIFICATION QUERIES
-- =====================================================
-- Run these queries to verify indexes were created:
-- SELECT schemaname, tablename, indexname, indexdef
-- FROM pg_indexes
-- WHERE schemaname = 'public'
-- AND tablename IN ('users', 'departments', 'documents', 'document_workflows', 'workflow_steps', 'approval_requests', 'audit_logs', 'leave_requests', 'payments', 'signature_requests')
-- ORDER BY tablename, indexname;

-- Check index usage:
-- SELECT schemaname, tablename, indexname, idx_scan, idx_tup_read, idx_tup_fetch
-- FROM pg_stat_user_indexes
-- WHERE schemaname = 'public'
-- ORDER BY idx_scan DESC;

-- =====================================================
-- ROLLBACK SCRIPT
-- =====================================================
-- To remove these indexes if needed:
-- DROP INDEX CONCURRENTLY IF EXISTS idx_departments_parent_dept_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_documents_parent_document_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_steps_approver_role_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_leave_requests_supporting_doc_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_payments_proof_document_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_signature_requests_signed_version_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_document_categories_parent_id_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_documents_title_content_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_steps_status_due_date_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_approval_requests_status_priority_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_audit_logs_action_timestamp_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_leave_requests_status_dates_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_payments_status_amount_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_signature_requests_status_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_documents_active_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_users_active_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_departments_active_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_workflow_steps_pending_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_approval_requests_pending_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_leave_requests_pending_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_payments_unverified_tenant_id;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_signature_requests_unsigned_tenant_id;