package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// StringSlice is a []string that persists as a PostgreSQL jsonb array.
// Use this instead of []string for gorm:"type:jsonb" fields, because
// pgx/v5 encodes a bare []string as a text[] literal, not JSON, which
// causes a type mismatch when the column is jsonb.
type StringSlice []string

// Value implements driver.Valuer — marshals the slice to a JSON byte array
// so the pgx driver sends it as a jsonb-compatible value.
func (s StringSlice) Value() (driver.Value, error) {
	if s == nil {
		return "[]", nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("StringSlice.Value: %w", err)
	}
	return string(b), nil
}

// Scan implements sql.Scanner — unmarshals JSON bytes/string back into the slice.
func (s *StringSlice) Scan(src interface{}) error {
	if src == nil {
		*s = StringSlice{}
		return nil
	}
	var b []byte
	switch v := src.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("StringSlice.Scan: unsupported type %T", src)
	}
	return json.Unmarshal(b, s)
}
