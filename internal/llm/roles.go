package llm

// Roles maps each ModelRole to a model id.
type Roles struct {
	Loop     string
	Extract  string
	Classify string
}

var _ ModelResolver = Roles{}

// DefaultRoles returns the built-in role mapping.
func DefaultRoles() Roles {
	return Roles{Loop: "claude-sonnet-5-5", Extract: "claude-sonnet-5-5", Classify: "claude-haiku-5-5"}
}

// RolesFromEnv starts from DefaultRoles and overrides each role from
// AI_MODEL_LOOP, AI_MODEL_EXTRACT and AI_MODEL_CLASSIFY when non-empty.
func RolesFromEnv(getenv func(string) string) Roles {
	r := DefaultRoles()
	if v := getenv("AI_MODEL_LOOP"); v != "" {
		r.Loop = v
	}
	if v := getenv("AI_MODEL_EXTRACT"); v != "" {
		r.Extract = v
	}
	if v := getenv("AI_MODEL_CLASSIFY"); v != "" {
		r.Classify = v
	}
	return r
}

// Model returns the model for role. An unknown role gets the Extract model.
func (r Roles) Model(role ModelRole) string {
	switch role {
	case RoleLoop:
		return r.Loop
	case RoleClassify:
		return r.Classify
	default:
		return r.Extract
	}
}
