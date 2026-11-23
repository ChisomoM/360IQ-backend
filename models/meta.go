package models

// TenantConfig represents structured configuration for a tenant
type TenantConfig struct {
	Branding TenantBranding `json:"branding"`
	Settings TenantSettings `json:"settings"`
}

// TenantBranding represents visual customization
type TenantBranding struct {
	LogoURL           string `json:"logo_url"`
	PrimaryColor      string `json:"primary_color"`      // e.g., #1a2b3c - main brand color
	SecondaryColor    string `json:"secondary_color"`    // e.g., #febb00 - secondary accent
	AccentColor       string `json:"accent_color"`       // e.g., #172E70 - tertiary accent
	DestructiveColor  string `json:"destructive_color"`  // e.g., #dc2626 - error/danger indicator
	SuccessColor      string `json:"success_color"`      // e.g., #10b981 - success/positive indicator
	ShortName         string `json:"short_name"`         // 360iq
	LongName          string `json:"long_name"`          // 360IQ
	Tagline           string `json:"tagline"`
}

// TenantSettings represents functional toggles
type TenantSettings struct {
	AllowPublicRegistration bool `json:"allow_public_reg"`
	Enforce2FA              bool `json:"enforce_2fa"`
}

// Tenant represents a tenant in the database
type Tenant struct {
	BaseModel
	Name     string `json:"name" gorm:"uniqueIndex;not null"`
	Status   string `json:"status" gorm:"index;default:'active'"` // active, inactive
	Type     string `json:"type" gorm:"default:'company';index"`  // parastetal, company, higher-education
	Config   string `json:"config" gorm:"type:jsonb"`             // JSON config for tenant
	Features string `json:"features" gorm:"type:jsonb"`           // JSON features flags
}

// IQ360Admin represents a platform (ControlHub) super admin user
type IQ360Admin struct {
	BaseModel
	Email        string `json:"email" gorm:"unique;not null"`
	PasswordHash string `json:"-" gorm:"not null"`
}

// TableName sets the table explicitly so it does not depend on GORM's naming of "IQ360".
func (IQ360Admin) TableName() string { return "iq360_admins" }
