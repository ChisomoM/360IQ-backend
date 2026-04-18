-- Migration: Add Analytics and Performance Indexes for Shared DB
-- Description: Optimizes query performance for analytics reports and tenant-scoped operations
-- Date: 2026-03-31
-- Phase: Shared DB Migration - Phase 7

-- =====================================================
-- CORE TENANT-SCOPED TABLES INDEXES
-- =====================================================

-- Users table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_users_tenant_email ON users(tenant_id, email);
CREATE INDEX IF NOT EXISTS idx_users_tenant_account_type ON users(tenant_id, account_type);
CREATE INDEX IF NOT EXISTS idx_users_tenant_role_id ON users(tenant_id, role_id);
CREATE INDEX IF NOT EXISTS idx_users_tenant_department_id ON users(tenant_id, department_id);
CREATE INDEX IF NOT EXISTS idx_users_tenant_created_at ON users(tenant_id, created_at);

-- Roles table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_roles_tenant_name ON roles(tenant_id, name);
CREATE INDEX IF NOT EXISTS idx_roles_tenant_level ON roles(tenant_id, level);

-- Permissions table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_permissions_tenant_code ON permissions(tenant_id, code);
CREATE INDEX IF NOT EXISTS idx_permissions_tenant_category ON permissions(tenant_id, category);

-- Departments table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_departments_tenant_code ON departments(tenant_id, code);
CREATE INDEX IF NOT EXISTS idx_departments_tenant_name ON departments(tenant_id, name);
CREATE INDEX IF NOT EXISTS idx_departments_tenant_parent_id ON departments(tenant_id, parent_dept_id);
CREATE INDEX IF NOT EXISTS idx_departments_tenant_active ON departments(tenant_id, is_active);

-- =====================================================
-- DOCUMENT MANAGEMENT INDEXES
-- =====================================================

-- Documents table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_documents_tenant_owner_id ON documents(tenant_id, owner_id);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_department_id ON documents(tenant_id, department_id);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_type ON documents(tenant_id, document_type);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_category ON documents(tenant_id, category);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_status ON documents(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_created_by ON documents(tenant_id, created_by_id);
CREATE INDEX IF NOT EXISTS idx_documents_tenant_created_at ON documents(tenant_id, created_at);

-- Document versions table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_document_versions_tenant_document_id ON document_versions(tenant_id, document_id);
CREATE INDEX IF NOT EXISTS idx_document_versions_tenant_version_number ON document_versions(tenant_id, version_number);

-- Document access logs table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_document_access_logs_tenant_document_id ON document_access_logs(tenant_id, document_id);
CREATE INDEX IF NOT EXISTS idx_document_access_logs_tenant_user_id ON document_access_logs(tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_document_access_logs_tenant_action ON document_access_logs(tenant_id, action);
CREATE INDEX IF NOT EXISTS idx_document_access_logs_tenant_created_at ON document_access_logs(tenant_id, created_at);

-- =====================================================
-- WORKFLOW INDEXES
-- =====================================================

-- Document workflows table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_document_workflows_tenant_document_id ON document_workflows(tenant_id, document_id);
CREATE INDEX IF NOT EXISTS idx_document_workflows_tenant_status ON document_workflows(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_document_workflows_tenant_initiated_by ON document_workflows(tenant_id, initiated_by_id);
CREATE INDEX IF NOT EXISTS idx_document_workflows_tenant_created_at ON document_workflows(tenant_id, created_at);

-- Workflow steps table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_workflow_steps_tenant_workflow_id ON workflow_steps(tenant_id, workflow_id);
CREATE INDEX IF NOT EXISTS idx_workflow_steps_tenant_approver_role_id ON workflow_steps(tenant_id, approver_role_id);
CREATE INDEX IF NOT EXISTS idx_workflow_steps_tenant_status ON workflow_steps(tenant_id, status);

-- =====================================================
-- APPROVAL SYSTEM INDEXES
-- =====================================================

-- Approval requests table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_approval_requests_tenant_type ON approval_requests(tenant_id, type);
CREATE INDEX IF NOT EXISTS idx_approval_requests_tenant_status ON approval_requests(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_approval_requests_tenant_requester_id ON approval_requests(tenant_id, requester_id);
CREATE INDEX IF NOT EXISTS idx_approval_requests_tenant_created_at ON approval_requests(tenant_id, created_at);

-- Approval history table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_approval_histories_tenant_request_id ON approval_histories(tenant_id, request_id);
CREATE INDEX IF NOT EXISTS idx_approval_histories_tenant_actor_id ON approval_histories(tenant_id, actor_id);
CREATE INDEX IF NOT EXISTS idx_approval_histories_tenant_action ON approval_histories(tenant_id, action);

-- =====================================================
-- AUDIT LOGS INDEXES
-- =====================================================

-- Audit logs table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_user_id ON audit_logs(tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_action ON audit_logs(tenant_id, action);
CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_resource ON audit_logs(tenant_id, resource);
CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_created_at ON audit_logs(tenant_id, created_at);

-- =====================================================
-- HR MODULE INDEXES
-- =====================================================

-- Staff profiles table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_user_id ON staff_profiles(tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_email ON staff_profiles(tenant_id, email);
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_national_id ON staff_profiles(tenant_id, national_id);
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_employment_number ON staff_profiles(tenant_id, employment_number);
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_employment_type ON staff_profiles(tenant_id, employment_type);
CREATE INDEX IF NOT EXISTS idx_staff_profiles_tenant_profile_status ON staff_profiles(tenant_id, profile_status);

-- Leave requests table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_leave_requests_tenant_staff_id ON leave_requests(tenant_id, staff_id);
CREATE INDEX IF NOT EXISTS idx_leave_requests_tenant_leave_type ON leave_requests(tenant_id, leave_type);
CREATE INDEX IF NOT EXISTS idx_leave_requests_tenant_status ON leave_requests(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_leave_requests_tenant_start_date ON leave_requests(tenant_id, start_date);
CREATE INDEX IF NOT EXISTS idx_leave_requests_tenant_end_date ON leave_requests(tenant_id, end_date);

-- =====================================================
-- PAYMENT INDEXES
-- =====================================================

-- Payments table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_payments_tenant_user_id ON payments(tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_payments_tenant_ref ON payments(tenant_id, payment_ref);
CREATE INDEX IF NOT EXISTS idx_payments_tenant_type ON payments(tenant_id, payment_type);
CREATE INDEX IF NOT EXISTS idx_payments_tenant_status ON payments(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_payments_tenant_verified_by ON payments(tenant_id, verified_by_id);
CREATE INDEX IF NOT EXISTS idx_payments_tenant_payment_date ON payments(tenant_id, payment_date);

-- =====================================================
-- SIGNATURE REQUESTS INDEXES
-- =====================================================

-- Signature requests table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_signature_requests_tenant_document_id ON signature_requests(tenant_id, document_id);
CREATE INDEX IF NOT EXISTS idx_signature_requests_tenant_signer_id ON signature_requests(tenant_id, signer_id);
CREATE INDEX IF NOT EXISTS idx_signature_requests_tenant_requested_by_id ON signature_requests(tenant_id, requested_by_id);
CREATE INDEX IF NOT EXISTS idx_signature_requests_tenant_status ON signature_requests(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_signature_requests_tenant_expires_at ON signature_requests(tenant_id, expires_at);

-- =====================================================
-- STAFF APPLICATIONS INDEXES
-- =====================================================

-- Staff applications table indexes (tenant-scoped)
CREATE INDEX IF NOT EXISTS idx_staff_applications_tenant_user_id ON staff_applications(tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_staff_applications_tenant_status ON staff_applications(tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_staff_applications_tenant_created_at ON staff_applications(tenant_id, created_at);

-- =====================================================
-- VERIFICATION QUERIES
-- =====================================================
-- Run these queries to verify indexes were created:
-- SELECT indexname, tablename FROM pg_indexes WHERE schemaname = 'public' AND tablename IN ('users', 'roles', 'permissions', 'departments', 'documents', 'document_workflows', 'approval_requests', 'audit_logs', 'staff_profiles', 'payments', 'signature_requests') ORDER BY tablename, indexname;

-- =====================================================
-- ROLLBACK SCRIPT
-- =====================================================
-- To remove these indexes if needed (be careful - this will drop ALL indexes on these tables):
-- DROP INDEX IF EXISTS idx_users_tenant_email;
-- DROP INDEX IF EXISTS idx_users_tenant_account_type;
-- DROP INDEX IF EXISTS idx_users_tenant_role_id;
-- DROP INDEX IF EXISTS idx_users_tenant_department_id;
-- DROP INDEX IF EXISTS idx_users_tenant_created_at;
-- DROP INDEX IF EXISTS idx_roles_tenant_name;
-- DROP INDEX IF EXISTS idx_roles_tenant_level;
-- DROP INDEX IF EXISTS idx_permissions_tenant_code;
-- DROP INDEX IF EXISTS idx_permissions_tenant_category;
-- DROP INDEX IF EXISTS idx_departments_tenant_code;
-- DROP INDEX IF EXISTS idx_departments_tenant_name;
-- DROP INDEX IF EXISTS idx_departments_tenant_parent_id;
-- DROP INDEX IF EXISTS idx_departments_tenant_active;
-- DROP INDEX IF EXISTS idx_documents_tenant_owner_id;
-- DROP INDEX IF EXISTS idx_documents_tenant_department_id;
-- DROP INDEX IF EXISTS idx_documents_tenant_type;
-- DROP INDEX IF EXISTS idx_documents_tenant_category;
-- DROP INDEX IF EXISTS idx_documents_tenant_status;
-- DROP INDEX IF EXISTS idx_documents_tenant_created_by;
-- DROP INDEX IF EXISTS idx_documents_tenant_created_at;
-- DROP INDEX IF EXISTS idx_document_versions_tenant_document_id;
-- DROP INDEX IF EXISTS idx_document_versions_tenant_version_number;
-- DROP INDEX IF EXISTS idx_document_access_logs_tenant_document_id;
-- DROP INDEX IF EXISTS idx_document_access_logs_tenant_user_id;
-- DROP INDEX IF EXISTS idx_document_access_logs_tenant_action;
-- DROP INDEX IF EXISTS idx_document_access_logs_tenant_created_at;
-- DROP INDEX IF EXISTS idx_document_workflows_tenant_document_id;
-- DROP INDEX IF EXISTS idx_document_workflows_tenant_status;
-- DROP INDEX IF EXISTS idx_document_workflows_tenant_initiated_by;
-- DROP INDEX IF EXISTS idx_document_workflows_tenant_created_at;
-- DROP INDEX IF EXISTS idx_workflow_steps_tenant_workflow_id;
-- DROP INDEX IF EXISTS idx_workflow_steps_tenant_approver_role_id;
-- DROP INDEX IF EXISTS idx_workflow_steps_tenant_status;
-- DROP INDEX IF EXISTS idx_approval_requests_tenant_type;
-- DROP INDEX IF EXISTS idx_approval_requests_tenant_status;
-- DROP INDEX IF EXISTS idx_approval_requests_tenant_requester_id;
-- DROP INDEX IF EXISTS idx_approval_requests_tenant_created_at;
-- DROP INDEX IF EXISTS idx_approval_histories_tenant_request_id;
-- DROP INDEX IF EXISTS idx_approval_histories_tenant_actor_id;
-- DROP INDEX IF EXISTS idx_approval_histories_tenant_action;
-- DROP INDEX IF EXISTS idx_audit_logs_tenant_user_id;
-- DROP INDEX IF EXISTS idx_audit_logs_tenant_action;
-- DROP INDEX IF EXISTS idx_audit_logs_tenant_resource;
-- DROP INDEX IF EXISTS idx_audit_logs_tenant_created_at;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_user_id;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_email;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_national_id;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_employment_number;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_employment_type;
-- DROP INDEX IF EXISTS idx_staff_profiles_tenant_profile_status;
-- DROP INDEX IF EXISTS idx_leave_requests_tenant_staff_id;
-- DROP INDEX IF EXISTS idx_leave_requests_tenant_leave_type;
-- DROP INDEX IF EXISTS idx_leave_requests_tenant_status;
-- DROP INDEX IF EXISTS idx_leave_requests_tenant_start_date;
-- DROP INDEX IF EXISTS idx_leave_requests_tenant_end_date;
-- DROP INDEX IF EXISTS idx_payments_tenant_user_id;
-- DROP INDEX IF EXISTS idx_payments_tenant_ref;
-- DROP INDEX IF EXISTS idx_payments_tenant_type;
-- DROP INDEX IF EXISTS idx_payments_tenant_status;
-- DROP INDEX IF EXISTS idx_payments_tenant_verified_by;
-- DROP INDEX IF EXISTS idx_payments_tenant_payment_date;
-- DROP INDEX IF EXISTS idx_signature_requests_tenant_document_id;
-- DROP INDEX IF NOT EXISTS idx_signature_requests_tenant_signer_id;
-- DROP INDEX IF EXISTS idx_signature_requests_tenant_requested_by_id;
-- DROP INDEX IF EXISTS idx_signature_requests_tenant_status;
-- DROP INDEX IF EXISTS idx_signature_requests_tenant_expires_at;
-- DROP INDEX IF EXISTS idx_staff_applications_tenant_user_id;
-- DROP INDEX IF EXISTS idx_staff_applications_tenant_status;
-- DROP INDEX IF EXISTS idx_staff_applications_tenant_created_at;
