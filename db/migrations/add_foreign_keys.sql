-- Migration: Add Foreign Key Constraints for Shared DB
-- Description: Ensures referential integrity across tenant-scoped tables
-- Date: 2026-03-31
-- Phase: Shared DB Migration - Phase 7

-- =====================================================
-- RBAC TABLES FOREIGN KEYS
-- =====================================================

-- role_permissions (Many-to-Many Join Table)
-- RoleID -> roles.id
ALTER TABLE role_permissions ADD CONSTRAINT fk_role_permissions_role
FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE CASCADE;

-- PermissionID -> permissions.id
ALTER TABLE role_permissions ADD CONSTRAINT fk_role_permissions_permission
FOREIGN KEY (permission_id) REFERENCES permissions(id) ON DELETE CASCADE;

-- =====================================================
-- USERS TABLE FOREIGN KEYS
-- =====================================================

-- Users.RoleSlug -> roles.slug (In multi-tenant, this is handled in 20260403_rbac_redesign_users.sql)

-- Users.DepartmentID -> departments.id
ALTER TABLE users ADD CONSTRAINT fk_users_department_id
FOREIGN KEY (department_id) REFERENCES departments(id) ON DELETE SET NULL;

-- =====================================================
-- DEPARTMENTS TABLE FOREIGN KEYS
-- =====================================================

-- Departments.ParentDeptID -> departments.id (self-reference)
ALTER TABLE departments ADD CONSTRAINT fk_departments_parent_dept_id
FOREIGN KEY (parent_dept_id) REFERENCES departments(id) ON DELETE SET NULL;

-- Departments.HeadOfDeptID -> users.id
ALTER TABLE departments ADD CONSTRAINT fk_departments_head_of_dept_id
FOREIGN KEY (head_of_dept_id) REFERENCES users(id) ON DELETE SET NULL;

-- =====================================================
-- DOCUMENTS TABLE FOREIGN KEYS
-- =====================================================

-- Documents.DepartmentID -> departments.id
ALTER TABLE documents ADD CONSTRAINT fk_documents_department_id
FOREIGN KEY (department_id) REFERENCES departments(id) ON DELETE SET NULL;

-- Documents.OwnerID -> users.id
ALTER TABLE documents ADD CONSTRAINT fk_documents_owner_id
FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE RESTRICT;

-- Documents.CreatedByID -> users.id
ALTER TABLE documents ADD CONSTRAINT fk_documents_created_by_id
FOREIGN KEY (created_by_id) REFERENCES users(id) ON DELETE RESTRICT;

-- Documents.LastModifiedByID -> users.id
ALTER TABLE documents ADD CONSTRAINT fk_documents_last_modified_by_id
FOREIGN KEY (last_modified_by_id) REFERENCES users(id) ON DELETE SET NULL;

-- Documents.ParentDocumentID -> documents.id (self-reference)
ALTER TABLE documents ADD CONSTRAINT fk_documents_parent_document_id
FOREIGN KEY (parent_document_id) REFERENCES documents(id) ON DELETE SET NULL;

-- =====================================================
-- DOCUMENT VERSIONS TABLE FOREIGN KEYS
-- =====================================================

-- DocumentVersions.DocumentID -> documents.id
ALTER TABLE document_versions ADD CONSTRAINT fk_document_versions_document_id
FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE;

-- =====================================================
-- DOCUMENT ACCESS LOGS TABLE FOREIGN KEYS
-- =====================================================

-- DocumentAccessLogs.DocumentID -> documents.id
ALTER TABLE document_access_logs ADD CONSTRAINT fk_document_access_logs_document_id
FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE;

-- DocumentAccessLogs.UserID -> users.id
ALTER TABLE document_access_logs ADD CONSTRAINT fk_document_access_logs_user_id
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT;

-- =====================================================
-- DOCUMENT WORKFLOWS TABLE FOREIGN KEYS
-- =====================================================

-- DocumentWorkflows.DocumentID -> documents.id
ALTER TABLE document_workflows ADD CONSTRAINT fk_document_workflows_document_id
FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE;

-- DocumentWorkflows.InitiatedByID -> users.id
ALTER TABLE document_workflows ADD CONSTRAINT fk_document_workflows_initiated_by_id
FOREIGN KEY (initiated_by_id) REFERENCES users(id) ON DELETE RESTRICT;

-- =====================================================
-- WORKFLOW STEPS TABLE FOREIGN KEYS
-- =====================================================

-- WorkflowSteps.WorkflowID -> document_workflows.id
ALTER TABLE workflow_steps ADD CONSTRAINT fk_workflow_steps_workflow_id
FOREIGN KEY (workflow_id) REFERENCES document_workflows(id) ON DELETE CASCADE;

-- WorkflowSteps.ApproverRoleID -> roles.id
ALTER TABLE workflow_steps ADD CONSTRAINT fk_workflow_steps_approver_role_id
FOREIGN KEY (approver_role_id) REFERENCES roles(id) ON DELETE RESTRICT;

-- WorkflowSteps.ApproverUserID -> users.id
ALTER TABLE workflow_steps ADD CONSTRAINT fk_workflow_steps_approver_user_id
FOREIGN KEY (approver_user_id) REFERENCES users(id) ON DELETE SET NULL;

-- WorkflowSteps.ApprovedByID -> users.id
ALTER TABLE workflow_steps ADD CONSTRAINT fk_workflow_steps_approved_by_id
FOREIGN KEY (approved_by_id) REFERENCES users(id) ON DELETE SET NULL;

-- =====================================================
-- APPROVAL REQUESTS TABLE FOREIGN KEYS
-- =====================================================

-- ApprovalRequests.RequesterID -> users.id
ALTER TABLE approval_requests ADD CONSTRAINT fk_approval_requests_requester_id
FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE RESTRICT;

-- =====================================================
-- APPROVAL HISTORIES TABLE FOREIGN KEYS
-- =====================================================

-- ApprovalHistories.RequestID -> approval_requests.id
ALTER TABLE approval_histories ADD CONSTRAINT fk_approval_histories_request_id
FOREIGN KEY (request_id) REFERENCES approval_requests(id) ON DELETE CASCADE;

-- ApprovalHistories.ActorID -> users.id
ALTER TABLE approval_histories ADD CONSTRAINT fk_approval_histories_actor_id
FOREIGN KEY (actor_id) REFERENCES users(id) ON DELETE RESTRICT;

-- =====================================================
-- AUDIT LOGS TABLE FOREIGN KEYS
-- =====================================================

-- AuditLogs.UserID -> users.id
ALTER TABLE audit_logs ADD CONSTRAINT fk_audit_logs_user_id
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT;

-- =====================================================
-- STAFF PROFILES TABLE FOREIGN KEYS
-- =====================================================

-- StaffProfiles.UserID -> users.id
ALTER TABLE staff_profiles ADD CONSTRAINT fk_staff_profiles_user_id
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

-- =====================================================
-- LEAVE REQUESTS TABLE FOREIGN KEYS
-- =====================================================

-- LeaveRequests.StaffID -> users.id
ALTER TABLE leave_requests ADD CONSTRAINT fk_leave_requests_staff_id
FOREIGN KEY (staff_id) REFERENCES users(id) ON DELETE RESTRICT;

-- LeaveRequests.SupportingDocID -> documents.id
ALTER TABLE leave_requests ADD CONSTRAINT fk_leave_requests_supporting_doc_id
FOREIGN KEY (supporting_doc_id) REFERENCES documents(id) ON DELETE SET NULL;

-- LeaveRequests.ApprovedByID -> users.id
ALTER TABLE leave_requests ADD CONSTRAINT fk_leave_requests_approved_by_id
FOREIGN KEY (approved_by_id) REFERENCES users(id) ON DELETE SET NULL;

-- =====================================================
-- PAYMENTS TABLE FOREIGN KEYS
-- =====================================================

-- Payments.UserID -> users.id
ALTER TABLE payments ADD CONSTRAINT fk_payments_user_id
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT;

-- Payments.ProofDocumentID -> documents.id
ALTER TABLE payments ADD CONSTRAINT fk_payments_proof_document_id
FOREIGN KEY (proof_document_id) REFERENCES documents(id) ON DELETE SET NULL;

-- Payments.VerifiedByID -> users.id
ALTER TABLE payments ADD CONSTRAINT fk_payments_verified_by_id
FOREIGN KEY (verified_by_id) REFERENCES users(id) ON DELETE SET NULL;

-- =====================================================
-- SIGNATURE REQUESTS TABLE FOREIGN KEYS
-- =====================================================

-- SignatureRequests.DocumentID -> documents.id
ALTER TABLE signature_requests ADD CONSTRAINT fk_signature_requests_document_id
FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE;

-- SignatureRequests.SignerID -> users.id
ALTER TABLE signature_requests ADD CONSTRAINT fk_signature_requests_signer_id
FOREIGN KEY (signer_id) REFERENCES users(id) ON DELETE CASCADE;

-- SignatureRequests.RequestedByID -> users.id
ALTER TABLE signature_requests ADD CONSTRAINT fk_signature_requests_requested_by_id
FOREIGN KEY (requested_by_id) REFERENCES users(id) ON DELETE CASCADE;

-- SignatureRequests.SignedVersionID -> document_versions.id
ALTER TABLE signature_requests ADD CONSTRAINT fk_signature_requests_signed_version_id
FOREIGN KEY (signed_version_id) REFERENCES document_versions(id) ON DELETE SET NULL;

-- =====================================================
-- STAFF APPLICATIONS TABLE FOREIGN KEYS
-- =====================================================

-- StaffApplications.UserID -> users.id
ALTER TABLE staff_applications ADD CONSTRAINT fk_staff_applications_user_id
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

-- =====================================================
-- VERIFICATION QUERIES
-- =====================================================
-- Run these queries to verify foreign keys were created:
-- SELECT conname, conrelid::regclass, confrelid::regclass, confupdtype, confdeltype
-- FROM pg_constraint
-- WHERE contype = 'f'
-- AND conrelid::regclass::text IN ('users', 'departments', 'documents', 'document_workflows', 'approval_requests', 'audit_logs', 'staff_profiles', 'payments', 'signature_requests')
-- ORDER BY conrelid::regclass::text, conname;

-- =====================================================
-- ROLLBACK SCRIPT
-- =====================================================
-- To remove these foreign keys if needed (be careful - this will break referential integrity):
-- ALTER TABLE users DROP CONSTRAINT IF EXISTS fk_users_role_id;
-- ALTER TABLE users DROP CONSTRAINT IF EXISTS fk_users_department_id;
-- ALTER TABLE departments DROP CONSTRAINT IF EXISTS fk_departments_parent_dept_id;
-- ALTER TABLE departments DROP CONSTRAINT IF EXISTS fk_departments_head_of_dept_id;
-- ALTER TABLE documents DROP CONSTRAINT IF EXISTS fk_documents_department_id;
-- ALTER TABLE documents DROP CONSTRAINT IF EXISTS fk_documents_owner_id;
-- ALTER TABLE documents DROP CONSTRAINT IF EXISTS fk_documents_created_by_id;
-- ALTER TABLE documents DROP CONSTRAINT IF EXISTS fk_documents_last_modified_by_id;
-- ALTER TABLE documents DROP CONSTRAINT IF EXISTS fk_documents_parent_document_id;
-- ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS fk_document_versions_document_id;
-- ALTER TABLE document_access_logs DROP CONSTRAINT IF EXISTS fk_document_access_logs_document_id;
-- ALTER TABLE document_access_logs DROP CONSTRAINT IF EXISTS fk_document_access_logs_user_id;
-- ALTER TABLE document_workflows DROP CONSTRAINT IF EXISTS fk_document_workflows_document_id;
-- ALTER TABLE document_workflows DROP CONSTRAINT IF EXISTS fk_document_workflows_initiated_by_id;
-- ALTER TABLE workflow_steps DROP CONSTRAINT IF EXISTS fk_workflow_steps_workflow_id;
-- ALTER TABLE workflow_steps DROP CONSTRAINT IF EXISTS fk_workflow_steps_approver_role_id;
-- ALTER TABLE workflow_steps DROP CONSTRAINT IF EXISTS fk_workflow_steps_approver_user_id;
-- ALTER TABLE workflow_steps DROP CONSTRAINT IF EXISTS fk_workflow_steps_approved_by_id;
-- ALTER TABLE approval_requests DROP CONSTRAINT IF EXISTS fk_approval_requests_requester_id;
-- ALTER TABLE approval_histories DROP CONSTRAINT IF EXISTS fk_approval_histories_request_id;
-- ALTER TABLE approval_histories DROP CONSTRAINT IF EXISTS fk_approval_histories_actor_id;
-- ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS fk_audit_logs_user_id;
-- ALTER TABLE staff_profiles DROP CONSTRAINT IF EXISTS fk_staff_profiles_user_id;
-- ALTER TABLE leave_requests DROP CONSTRAINT IF EXISTS fk_leave_requests_staff_id;
-- ALTER TABLE leave_requests DROP CONSTRAINT IF EXISTS fk_leave_requests_supporting_doc_id;
-- ALTER TABLE leave_requests DROP CONSTRAINT IF EXISTS fk_leave_requests_approved_by_id;
-- ALTER TABLE payments DROP CONSTRAINT IF EXISTS fk_payments_user_id;
-- ALTER TABLE payments DROP CONSTRAINT IF EXISTS fk_payments_proof_document_id;
-- ALTER TABLE payments DROP CONSTRAINT IF EXISTS fk_payments_verified_by_id;
-- ALTER TABLE signature_requests DROP CONSTRAINT IF EXISTS fk_signature_requests_document_id;
-- ALTER TABLE signature_requests DROP CONSTRAINT IF EXISTS fk_signature_requests_signer_id;
-- ALTER TABLE signature_requests DROP CONSTRAINT IF EXISTS fk_signature_requests_requested_by_id;
-- ALTER TABLE signature_requests DROP CONSTRAINT IF EXISTS fk_signature_requests_signed_version_id;
-- ALTER TABLE staff_applications DROP CONSTRAINT IF EXISTS fk_staff_applications_user_id;