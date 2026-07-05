package onboarding

// SubmitRequest is the payload when a company submits corporate onboarding details.
type SubmitRequest struct {
	CompanyName        string   `json:"company_name" binding:"required"`
	CompanyType        string   `json:"company_type" binding:"required"` // e.g. enterprise, agency, reseller, partner, vendor
	RegistrationNumber string   `json:"registration_number" binding:"required"`
	TaxNumber          string   `json:"tax_number"`
	Location           string   `json:"location" binding:"required"`
	District           string   `json:"district" binding:"required"`
	Province           string   `json:"province" binding:"required"`
	ContactEmail       string   `json:"contact_email" binding:"required,email"`
	ContactPhone       string   `json:"contact_phone" binding:"required"`
	CommercialLead     string   `json:"commercial_lead" binding:"required"` // primary contact person
	IndustryVerticals  []string `json:"industry_verticals"`                 // target sectors
	ExpectedPipeline   float64  `json:"expected_pipeline"`                  // annual B2B pipeline value
	SalesTeamSize      int      `json:"sales_team_size"`                    // number of agents
	IntegrationsConfig []string `json:"integrations_config"`                // email, sms, telephone, erp, espf
}

// DocumentDTO represents a compliance document uploaded by the company.
type DocumentDTO struct {
	ID                 string `json:"id"`
	DocumentType       string `json:"document_type"`
	FilePath           string `json:"file_path"`
	FileSize           int64  `json:"file_size"`
	VerificationStatus string `json:"verification_status"`
	RejectionReason    string `json:"rejection_reason,omitempty"`
	CreatedAt          string `json:"created_at"`
}

// OnboardingResponse returns the full onboarding status and reviews.
type OnboardingResponse struct {
	ID                  string          `json:"id"`
	TenantID            string          `json:"tenant_id"`
	CompanyName        string          `json:"company_name"`
	CompanyType        string          `json:"company_type"`
	RegistrationNumber  string          `json:"registration_number"`
	TaxNumber           string          `json:"tax_number,omitempty"`
	Location            string          `json:"location"`
	District            string          `json:"district"`
	Province            string          `json:"province"`
	ContactEmail        string          `json:"contact_email"`
	ContactPhone        string          `json:"contact_phone"`
	CommercialLead      string          `json:"commercial_lead"`
	IndustryVerticals   []string        `json:"industry_verticals"`
	ExpectedPipeline    float64         `json:"expected_pipeline"`
	SalesTeamSize       int             `json:"sales_team_size"`
	IntegrationsConfig  []string        `json:"integrations_config"`
	State               string          `json:"state"`
	SubmittedAt         string          `json:"submitted_at,omitempty"`
	ReviewedAt          string          `json:"reviewed_at,omitempty"`
	ReviewNotes         string          `json:"review_notes,omitempty"`
	AdminNotes          string          `json:"admin_notes,omitempty"`
	InfoRequestedFields string          `json:"info_requested_fields,omitempty"`
	Documents           []DocumentDTO   `json:"documents"`
	CreatedAt           string          `json:"created_at"`
	InvitationStatus    string          `json:"invitation_status,omitempty"`
	InvitationExpiresAt string          `json:"invitation_expires_at,omitempty"`
	AdminSetupLink      string          `json:"admin_setup_link,omitempty"` // ControlHub claim URL
	Timeline            []TimelineEvent `json:"timeline,omitempty"`
}

// TimelineEvent is a single audit entry in the onboarding activity history.
type TimelineEvent struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	Resource   string `json:"resource"`
	ResourceID string `json:"resource_id"`
	Details    string `json:"details"`
	ActorLabel string `json:"actor_label"`
	CreatedAt  string `json:"created_at"`
}

// AdminTransitionRequest is the payload for advancing an onboarding lifecycle state.
type AdminTransitionRequest struct {
	State               string `json:"state" binding:"required"` // UNDER_REVIEW, INFO_REQUESTED, APPROVED, REJECTED, ACTIVE, SUSPENDED, DEACTIVATED
	Notes               string `json:"notes"`                    // Visible to the company
	AdminNotes          string `json:"admin_notes"`              // Private reviewer notes
	InfoRequestedFields string `json:"info_requested_fields"`
}

// VerifyDocumentRequest is the payload for approving or rejecting a specific compliance document.
type VerifyDocumentRequest struct {
	Status string `json:"status" binding:"required"` // VERIFIED, REJECTED
	Reason string `json:"reason"`
}

// ClaimInvitationRequest is the payload when the primary contact claims the admin setup token.
type ClaimInvitationRequest struct {
	Token     string `json:"token" binding:"required"`
	Password  string `json:"password"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// InvitationPreviewResponse describes what the claim link will do before submission.
type InvitationPreviewResponse struct {
	Valid           bool   `json:"valid"`
	ExistingAccount bool   `json:"existing_account"`
	Email           string `json:"email,omitempty"`
	FirstName       string `json:"first_name,omitempty"`
	LastName        string `json:"last_name,omitempty"`
	CompanyName     string `json:"company_name,omitempty"`
	Token           string `json:"token,omitempty"`
}

// ResendInvitationRequest is the payload for resending an invitation.
type ResendInvitationRequest struct {
	Email string `json:"email"` // Optional new email address
}
