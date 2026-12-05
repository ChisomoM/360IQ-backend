package hr

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// Errors the handler maps to HTTP answers.
var (
	ErrNotFound  = errors.New("not found")
	ErrInvalid   = errors.New("invalid")
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
)

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func forbidden(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrForbidden, fmt.Sprintf(format, args...))
}

func conflict(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

// UserMessage is the text after the error kind, for showing to the user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, k := range []error{ErrInvalid, ErrForbidden, ErrConflict, ErrNotFound} {
		if i := strings.Index(msg, k.Error()+": "); i >= 0 {
			return msg[i+len(k.Error())+2:]
		}
	}
	return msg
}

// notFound turns gorm's missing-row error into ErrNotFound and leaves others alone.
func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// clean drops the conditions of the request's tenant-scoped session. Every query
// in this package names its tenant itself, with qualified columns, so joins work.
func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }
