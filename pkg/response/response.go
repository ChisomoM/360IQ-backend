package response

// Response represents the standard API response structure.
// Every response always contains all three fields:
//
//	{ "status": 0|1, "message": "...", "data": ... }
type Response struct {
	Status  int         `json:"status"` // 0 = success, 1 = error
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
}

// Success returns a success response with data
func Success(data interface{}) Response {
	return Response{
		Status:  0,
		Message: "success",
		Data:    data,
	}
}

// SuccessWithMessage returns a success response with custom message and data
func SuccessWithMessage(message string, data interface{}) Response {
	return Response{
		Status:  0,
		Message: message,
		Data:    data,
	}
}

// Error returns an error response with a null data field.
func Error(message string) Response {
	return Response{
		Status:  1,
		Message: message,
		Data:    nil,
	}
}

// ErrorWithData returns an error response with additional context (e.g. validation errors).
func ErrorWithData(message string, data interface{}) Response {
	return Response{
		Status:  1,
		Message: message,
		Data:    data,
	}
}

// PrepareListResponse returns a paginated list response
func PrepareListResponse(items interface{}, total, page, limit int) Response {
	return Response{
		Status:  0,
		Message: "success",
		Data: map[string]interface{}{
			"items": items,
			"pagination": map[string]interface{}{
				"total": total,
				"page":  page,
				"limit": limit,
				"pages": (total + limit - 1) / limit,
			},
		},
	}
}

// ===== Maker-Checker Action Codes =====

type MakerCheckerActionCode struct {
	Value       string `json:"value"`       // e.g., "user.delete"
	Label       string `json:"label"`       // e.g., "User Deletion"
	Resource    string `json:"resource"`    // e.g., "user"
	Description string `json:"description"` // Detailed explanation
}

// ActionCodesByResource maps resource types to their available actions
var ActionCodesByResource = map[string][]MakerCheckerActionCode{
	"user": {
		{
			Value:       "user.delete",
			Label:       "User Deletion",
			Resource:    "user",
			Description: "Permanently delete a user account from the system",
		},
		{
			Value:       "user.create",
			Label:       "User Creation",
			Resource:    "user",
			Description: "Create a new user account",
		},
		{
			Value:       "user.edit",
			Label:       "User Edit",
			Resource:    "user",
			Description: "Modify user account details or permissions",
		},
		{
			Value:       "user.deactivate",
			Label:       "User Deactivation",
			Resource:    "user",
			Description: "Disable user access without deletion",
		},
	},
	"document": {
		{
			Value:       "document.approve",
			Label:       "Document Approval",
			Resource:    "document",
			Description: "Approve a document for final publication or usage",
		},
		{
			Value:       "document.delete",
			Label:       "Document Deletion",
			Resource:    "document",
			Description: "Permanently delete a document from the system",
		},
		{
			Value:       "document.publish",
			Label:       "Document Publishing",
			Resource:    "document",
			Description: "Publish a document to specified audience",
		},
	},
	"payment": {
		{
			Value:       "payment.process",
			Label:       "Payment Processing",
			Resource:    "payment",
			Description: "Process and authorize financial transactions",
		},
		{
			Value:       "payment.refund",
			Label:       "Payment Refund",
			Resource:    "payment",
			Description: "Refund a processed payment or transaction",
		},
	},
	"role": {
		{
			Value:       "role.assign",
			Label:       "Role Assignment",
			Resource:    "role",
			Description: "Assign roles to users",
		},
		{
			Value:       "role.revoke",
			Label:       "Role Revocation",
			Resource:    "role",
			Description: "Remove roles from users",
		},
	},
	"permission": {
		{
			Value:       "permission.assign",
			Label:       "Permission Assignment",
			Resource:    "permission",
			Description: "Grant permissions to roles or users",
		},
	},
}

// GetAllActionCodes returns a flat list of all available action codes
func GetAllActionCodes() []MakerCheckerActionCode {
	var codes []MakerCheckerActionCode
	for _, resourceCodes := range ActionCodesByResource {
		codes = append(codes, resourceCodes...)
	}
	return codes
}

// GetActionCodesForResource returns action codes filtered by resource type
func GetActionCodesForResource(resource string) []MakerCheckerActionCode {
	if codes, ok := ActionCodesByResource[resource]; ok {
		return codes
	}
	return []MakerCheckerActionCode{}
}
