package services

import (
	"backend/models"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type WorkflowService struct {
	emailService *EmailService
}

func NewWorkflowService(emailService *EmailService) *WorkflowService {
	return &WorkflowService{
		emailService: emailService,
	}
}

// CreateWorkflow initializes a new multi-step workflow for a document
func (s *WorkflowService) CreateWorkflow(db *gorm.DB, docID uuid.UUID, initiatorID uuid.UUID, workflowType string, steps []models.WorkflowStep) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 0. Set document status to in_review
		if err := tx.Model(&models.Document{}).Where("id = ?", docID).Update("status", "in_review").Error; err != nil {
			return err
		}

		// 1. Create Workflow Header
		workflow := models.DocumentWorkflow{
			DocumentID:    docID,
			WorkflowType:  workflowType,
			Status:        "pending",
			TotalSteps:    len(steps),
			InitiatedByID: initiatorID,
		}

		if err := tx.Create(&workflow).Error; err != nil {
			return err
		}

		// 2. Create Workflow Steps
		for i := range steps {
			steps[i].WorkflowID = workflow.ID
			steps[i].StepNumber = i + 1
			steps[i].Status = "pending"
			if i > 0 {
				// Steps beyond the first one are 'waiting' for preceding steps
				steps[i].Status = "pending"
			}

			if err := tx.Create(&steps[i]).Error; err != nil {
				return err
			}
		}

		// 3. Send notification for first step
		if len(steps) > 0 {
			firstStep := steps[0]
			firstStep.Workflow = workflow
			// Need to preload document
			var doc models.Document
			if err := tx.First(&doc, docID).Error; err == nil {
				firstStep.Workflow.Document = doc
			}
			// Use outer db (not tx) — the transaction may be committed by the time the goroutine runs
			go s.sendWorkflowNotification(db, &firstStep, "created", "")
		}

		return nil
	})
}

// GetWorkflow retrieves a workflow with its steps
func (s *WorkflowService) GetWorkflow(db *gorm.DB, id uuid.UUID) (*models.DocumentWorkflow, error) {
	var wf models.DocumentWorkflow
	if err := db.Preload("Document").Preload("Steps.ApproverRole").Preload("Steps.ApproverUser").First(&wf, id).Error; err != nil {
		return nil, err
	}
	return &wf, nil
}

// GetDocumentWorkflows retrieves all workflows for a given document, newest first
func (s *WorkflowService) GetDocumentWorkflows(db *gorm.DB, docID uuid.UUID) ([]models.DocumentWorkflow, error) {
	var workflows []models.DocumentWorkflow
	err := db.
		Preload("Steps.ApproverRole").
		Preload("Steps.ApproverUser").
		Preload("Steps.ApprovedBy").
		Where("document_id = ?", docID).
		Order("created_at DESC").
		Find(&workflows).Error
	return workflows, err
}

// ListWorkflows returns all workflows for the tenant, newest first, with document preloaded
func (s *WorkflowService) ListWorkflows(db *gorm.DB) ([]models.DocumentWorkflow, error) {
	var workflows []models.DocumentWorkflow
	err := db.
		Preload("Document").
		Preload("Steps").
		Order("created_at DESC").
		Find(&workflows).Error
	return workflows, err
}

// ApproveStep handles a single step approval and progresses the workflow
func (s *WorkflowService) ApproveStep(db *gorm.DB, stepID uuid.UUID, actorID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. Get current step (preload Document so email bodies have the title)
		var step models.WorkflowStep
		if err := tx.Preload("Workflow.Document").Preload("ApproverRole").First(&step, stepID).Error; err != nil {
			return err
		}

		if step.Status != "pending" {
			return errors.New("step is not in pending status")
		}

		// 2. Enforce authorization - actor must match approver requirements
		if err := s.validateStepApprover(tx, &step, actorID); err != nil {
			return err
		}

		// 3. Update step status
		now := time.Now()
		step.Status = "approved"
		step.ApprovedAt = &now
		step.ApprovedByID = &actorID
		step.Comments = comments

		if err := tx.Save(&step).Error; err != nil {
			return err
		}

		// 4. Progress workflow or complete it
		workflow := step.Workflow
		if step.StepNumber == workflow.TotalSteps {
			// Complete workflow
			workflow.Status = "approved"
			workflow.CompletedAt = &now
			if err := tx.Save(&workflow).Error; err != nil {
				return err
			}
			if err := tx.Model(&models.Document{}).Where("id = ?", workflow.DocumentID).Update("status", "approved").Error; err != nil {
				return err
			}
		} else {
			// Increment current step
			workflow.CurrentStepIndex = step.StepNumber
			if err := tx.Save(&workflow).Error; err != nil {
				return err
			}
		}

		// 5. Send notifications
		if step.StepNumber == workflow.TotalSteps {
			// Workflow completed - notify initiator
			if s.emailService != nil {
				var initiator models.User
				if err := tx.Select("email").First(&initiator, workflow.InitiatedByID).Error; err == nil {
					initiatorEmail := initiator.Email
					docTitle := step.Workflow.Document.Title
					go func() {
						subject := "Workflow Completed Successfully"
						body := fmt.Sprintf("Hello,\n\nThe workflow for document '%s' has been completed successfully.\n\nAll steps have been approved.\n\nRegards,\nWorkflow System", docTitle)
						s.emailService.SendEmail(initiatorEmail, subject, body)
					}()
				}
			}
		} else {
			// Notify next approver — use outer db, not tx
			var nextStep models.WorkflowStep
			if err := db.Where("workflow_id = ? AND step_number = ?", workflow.ID, step.StepNumber+1).First(&nextStep).Error; err == nil {
				nextStep.Workflow = workflow
				var doc models.Document
				if err := db.First(&doc, workflow.DocumentID).Error; err == nil {
					nextStep.Workflow.Document = doc
				}
				go s.sendWorkflowNotification(db, &nextStep, "approved", "")
			}
		}

		return nil
	})
}

// RejectStep rejects a document at a specific step, cancelling the whole workflow
func (s *WorkflowService) RejectStep(db *gorm.DB, stepID uuid.UUID, actorID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var step models.WorkflowStep
		if err := tx.Preload("Workflow.Document").Preload("ApproverRole").First(&step, stepID).Error; err != nil {
			return err
		}

		// Enforce authorization - actor must match approver requirements
		if err := s.validateStepApprover(tx, &step, actorID); err != nil {
			return err
		}

		now := time.Now()
		step.Status = "rejected"
		step.ApprovedAt = &now
		step.ApprovedByID = &actorID
		step.Comments = comments
		if err := tx.Save(&step).Error; err != nil {
			return err
		}

		// Cancel workflow
		if err := tx.Model(&models.DocumentWorkflow{}).Where("id = ?", step.WorkflowID).Updates(map[string]interface{}{
			"status":       "rejected",
			"completed_at": &now,
		}).Error; err != nil {
			return err
		}

		// Update document status
		if err := tx.Model(&models.Document{}).Where("id = ?", step.Workflow.DocumentID).Update("status", "rejected").Error; err != nil {
			return err
		}

		// Send notification to initiator
		if s.emailService != nil {
			var initiator models.User
			if err := tx.Select("email").First(&initiator, step.Workflow.InitiatedByID).Error; err == nil {
				initiatorEmail := initiator.Email
				docTitle := step.Workflow.Document.Title
				stepNum := step.StepNumber
				go func() {
					subject := "Workflow Rejected"
					body := fmt.Sprintf("Hello,\n\nThe workflow for document '%s' has been rejected at step %d.\n\nComments: %s\n\nRegards,\nWorkflow System", docTitle, stepNum, comments)
					s.emailService.SendEmail(initiatorEmail, subject, body)
				}()
			}
		}

		return nil
	})
}

// GetPendingApprovals returns steps that the user can currently approve
func (s *WorkflowService) GetPendingApprovals(db *gorm.DB, user *models.User) ([]models.WorkflowStep, error) {
	var steps []models.WorkflowStep

	// Query for steps that are:
	// 1. Pending
	// 2. The CURRENT step for their workflow (Workflow.CurrentStepIndex + 1 == StepNumber)
	// 3. User matches via Role OR specific User ID

	// Fetch user's role ID by slug for comparison
	var userRole models.Role
	roleID := uuid.Nil
	if user.RoleSlug != "" {
		// db is the tenant-scoped middleware session (WHERE tenant_id = ?).
		// Filter by tenant_id explicitly as well so this remains correct if
		// called from a context that passes a non-scoped db.
		if err := db.
			Where("tenant_id = ? AND slug = ?", user.TenantID, user.RoleSlug).
			First(&userRole).Error; err == nil {
			roleID = userRole.ID
		}
	}

	query := db.Table("workflow_steps").
		Joins("JOIN document_workflows ON workflow_steps.workflow_id = document_workflows.id").
		Where("workflow_steps.status = ?", "pending").
		Where("workflow_steps.step_number = document_workflows.current_step_index + 1")

	// Filter: step must be assigned to this user's role or directly to this user
	query = query.Where("workflow_steps.approver_role_id = ? OR workflow_steps.approver_user_id = ?", roleID, user.ID)

	if err := query.Preload("Workflow.Document").Preload("ApproverRole").Find(&steps).Error; err != nil {
		return nil, err
	}

	return steps, nil
}

// RequestChanges rejects the current step and requests revision, resetting workflow
func (s *WorkflowService) RequestChanges(db *gorm.DB, stepID uuid.UUID, actorID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var step models.WorkflowStep
		if err := tx.Preload("Workflow").Preload("ApproverRole").First(&step, stepID).Error; err != nil {
			return err
		}

		// Enforce authorization
		if err := s.validateStepApprover(tx, &step, actorID); err != nil {
			return err
		}

		// Mark current step as rejected with change request
		now := time.Now()
		step.Status = "rejected"
		step.ApprovedAt = &now
		step.ApprovedByID = &actorID
		step.Comments = comments
		if err := tx.Save(&step).Error; err != nil {
			return err
		}

		// Cancel the workflow
		workflow := step.Workflow
		if err := tx.Model(&models.DocumentWorkflow{}).Where("id = ?", workflow.ID).Updates(map[string]interface{}{
			"status":             "rejected",
			"completed_at":       &now,
			"current_step_index": 0,
		}).Error; err != nil {
			return err
		}

		// Set document to changes_requested (not rejected)
		if err := tx.Model(&models.Document{}).Where("id = ?", workflow.DocumentID).Update("status", "changes_requested").Error; err != nil {
			return err
		}

		// Notify initiator with change request details
		if s.emailService != nil {
			var initiator models.User
			var doc models.Document
			if err := tx.First(&initiator, workflow.InitiatedByID).Error; err == nil {
				if err := tx.First(&doc, workflow.DocumentID).Error; err == nil {
					initiatorEmail := initiator.Email
					docTitle := doc.Title
					stepNum := step.StepNumber
					go func() {
						subject := "Document Review: Changes Requested"
						body := fmt.Sprintf("Hello,\n\nChanges have been requested for document '%s' at step %d.\n\nComments: %s\n\nPlease revise and resubmit the document for approval.\n\nRegards,\nWorkflow System", docTitle, stepNum, comments)
						s.emailService.SendEmail(initiatorEmail, subject, body)
					}()
				}
			}
		}

		return nil
	})
}

// validateStepApprover enforces that the actor is authorized to approve this step
func (s *WorkflowService) validateStepApprover(db *gorm.DB, step *models.WorkflowStep, actorID uuid.UUID) error {
	// Check if step requires a specific user
	if step.ApproverUserID != nil && *step.ApproverUserID != uuid.Nil {
		if *step.ApproverUserID != actorID {
			return errors.New("only the assigned user can approve this step")
		}
		return nil
	}

	// Check if actor has the required role
	if step.ApproverRoleID != uuid.Nil {
		var actor models.User
		if err := db.First(&actor, actorID).Error; err != nil {
			return errors.New("actor not found")
		}

		// Fetch actor's role
		var actorRole models.Role
		if err := db.Where("slug = ?", actor.RoleSlug).First(&actorRole).Error; err != nil {
			return errors.New("actor has no assigned role")
		}

		// Compare role IDs
		if actorRole.ID != step.ApproverRoleID {
			return errors.New("actor does not have the required role to approve this step")
		}
		return nil
	}

	return errors.New("step has no approver configured")
}

// getApproverEmails returns emails of users who should be notified for a step
func (s *WorkflowService) getApproverEmails(db *gorm.DB, step *models.WorkflowStep) ([]string, error) {
	var emails []string

	if step.ApproverUserID != nil && *step.ApproverUserID != uuid.Nil {
		// Specific user assigned
		var user models.User
		if err := db.Select("email").First(&user, *step.ApproverUserID).Error; err == nil {
			emails = append(emails, user.Email)
		}
	} else if step.ApproverRoleID != uuid.Nil {
		// Role-based - get all users with this role
		var users []models.User
		if err := db.Joins("JOIN roles ON users.role_slug = roles.slug").
			Where("roles.id = ? AND users.is_active = ?", step.ApproverRoleID, true).
			Select("users.email").
			Find(&users).Error; err == nil {
			for _, user := range users {
				emails = append(emails, user.Email)
			}
		}
	}

	return emails, nil
}

// sendWorkflowNotification sends email notification for workflow events
func (s *WorkflowService) sendWorkflowNotification(db *gorm.DB, step *models.WorkflowStep, eventType string, initiatorEmail string) {
	if s.emailService == nil {
		return // Email service not configured
	}

	emails, err := s.getApproverEmails(db, step)
	if err != nil || len(emails) == 0 {
		return
	}

	var subject, body string
	switch eventType {
	case "created":
		subject = "New Workflow Approval Request"
		body = fmt.Sprintf("Hello,\n\nA new workflow approval request has been created for document: %s\n\nPlease review and take action.\n\nRegards,\nWorkflow System", step.Workflow.Document.Title)
	case "approved":
		subject = "Workflow Step Approved"
		body = fmt.Sprintf("Hello,\n\nA workflow step has been approved for document: %s\n\nThe workflow is progressing to the next step.\n\nRegards,\nWorkflow System", step.Workflow.Document.Title)
	case "rejected":
		subject = "Workflow Step Rejected"
		body = fmt.Sprintf("Hello,\n\nA workflow step has been rejected for document: %s\n\nPlease review the rejection comments.\n\nRegards,\nWorkflow System", step.Workflow.Document.Title)
	}

	// Send to approvers
	for _, email := range emails {
		go func(to string) {
			s.emailService.SendEmail(to, subject, body)
		}(email)
	}

	// Also notify initiator for rejections
	if eventType == "rejected" && initiatorEmail != "" {
		go func() {
			s.emailService.SendEmail(initiatorEmail, subject, body)
		}()
	}
}
