package models

// TenantConfig represents structured configuration for a tenant
type TenantConfig struct {
	Branding TenantBranding `json:"branding"`
	Settings TenantSettings `json:"settings"`
}

// TenantBranding represents visual customization
type TenantBranding struct {
	LogoURL      string `json:"logo_url"`
	PrimaryColor string `json:"primary_color"` // e.g., #1a2b3c
	ShortName    string `json:"short_name"`    // avec
	LongName     string `json:"long_name"`     // AVEC (Association for Vocational and Educational Change)
	Tagline      string `json:"tagline"`
}

// TenantSettings represents functional toggles
type TenantSettings struct {
	AllowPublicRegistration bool `json:"allow_public_reg"`
	Enforce2FA              bool `json:"enforce_2fa"`
}

// Tenant represents a tenant in the meta database
type Tenant struct {
	BaseModel
	Name     string `json:"name" gorm:"uniqueIndex;not null"`
	DBName   string `json:"db_name" gorm:"uniqueIndex;not null"`
	Status   string `json:"status" gorm:"index;default:'active'"` // active, inactive
	Type     string `json:"type" gorm:"default:'company';index"`  // parastetal, company, higher-education
	Config   string `json:"config" gorm:"type:jsonb"`             // JSON config for tenant
	Features string `json:"features" gorm:"type:jsonb"`           // JSON features flags
}

// AvecAdmin represents a super admin user
type AvecAdmin struct {
	BaseModel
	Email        string `json:"email" gorm:"unique;not null"`
	PasswordHash string `json:"-" gorm:"not null"`
}
