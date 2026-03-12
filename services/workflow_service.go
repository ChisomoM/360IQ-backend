package services

import (
	"backend/models"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type WorkflowService struct {
}

func NewWorkflowService() *WorkflowService {
	return &WorkflowService{}
}

// CreateWorkflow initializes a new multi-step workflow for a document
func (s *WorkflowService) CreateWorkflow(db *gorm.DB, docID uuid.UUID, initiatorID uuid.UUID, workflowType string, steps []models.WorkflowStep) error {
	return db.Transaction(func(tx *gorm.DB) error {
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

// ApproveStep handles a single step approval and progresses the workflow
func (s *WorkflowService) ApproveStep(db *gorm.DB, stepID uuid.UUID, actorID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. Get current step
		var step models.WorkflowStep
		if err := tx.Preload("Workflow").First(&step, stepID).Error; err != nil {
			return err
		}

		if step.Status != "pending" {
			return errors.New("step is not in pending status")
		}

		// 2. Update step status
		now := time.Now()
		step.Status = "approved"
		step.ApprovedAt = &now
		step.ApprovedByID = &actorID
		step.Comments = comments

		if err := tx.Save(&step).Error; err != nil {
			return err
		}

		// 3. Progress workflow or complete it
		workflow := step.Workflow
		if step.StepNumber == workflow.TotalSteps {
			// Complete workflow
			workflow.Status = "approved"
			workflow.CompletedAt = &now
			tx.Save(&workflow)

			// Optional: Update document status to 'approved'
			tx.Model(&models.Document{}).Where("id = ?", workflow.DocumentID).Update("status", "approved")
		} else {
			// Increment current step
			workflow.CurrentStepIndex = step.StepNumber
			tx.Save(&workflow)
		}

		return nil
	})
}

// RejectStep rejects a document at a specific step, cancelling the whole workflow
func (s *WorkflowService) RejectStep(db *gorm.DB, stepID uuid.UUID, actorID uuid.UUID, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var step models.WorkflowStep
		if err := tx.Preload("Workflow").First(&step, stepID).Error; err != nil {
			return err
		}

		now := time.Now()
		step.Status = "rejected"
		step.ApprovedAt = &now
		step.ApprovedByID = &actorID
		step.Comments = comments
		tx.Save(&step)

		// Cancel workflow
		tx.Model(&models.DocumentWorkflow{}).Where("id = ?", step.WorkflowID).Updates(map[string]interface{}{
			"status":       "rejected",
			"completed_at": &now,
		})

		// Optional: Update document status
		tx.Model(&models.Document{}).Where("id = ?", step.Workflow.DocumentID).Update("status", "rejected")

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

	query := db.Table("workflow_steps").
		Joins("JOIN document_workflows ON workflow_steps.workflow_id = document_workflows.id").
		Where("workflow_steps.status = ?", "pending").
		Where("workflow_steps.step_number = document_workflows.current_step_index + 1")

	// Filter by approver requirements
	if user.Role.Level == "global" {
		// Global admins can potentially see all, but usually we filter by their assigned role
		query = query.Where("workflow_steps.approver_role_id = ? OR workflow_steps.approver_user_id = ?", user.RoleID, user.ID)
	} else {
		query = query.Where("workflow_steps.approver_role_id = ? OR workflow_steps.approver_user_id = ?", user.RoleID, user.ID)
	}

	if err := query.Preload("Workflow.Document").Find(&steps).Error; err != nil {
		return nil, err
	}

	return steps, nil
}
