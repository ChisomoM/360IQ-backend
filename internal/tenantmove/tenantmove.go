// Package tenantmove moves one tenant from an old tenant id (a text id such as
// "360iq") to a new UUID: every database row that carries the id, the tenant
// record in the tenants table, queued background jobs, and the tenant's files
// in object storage.
//
// It is a one-off operation for an environment whose application is stopped.
// The default is a dry run that only reads and reports counts. With Apply set:
//
//  1. Files are copied from the old bucket to the new one. The old bucket is
//     never changed or deleted. Every old object must then exist in the new
//     bucket with the same size.
//  2. All database changes run in one transaction: foreign keys that involve a
//     tenant column are dropped, the rows are updated, the keys are added back
//     (which checks every row again), and the old id is counted once more. Any
//     error rolls the whole transaction back.
//
// If step 1 fails, the database is untouched and the old bucket still holds
// every file: run again. If step 2 fails, the database is as it was and the new
// bucket only holds copies: run again, already copied files are skipped. Once
// the transaction has committed, a further run finds nothing under the old id,
// reports "already moved" and only checks the files again.
//
// Columns are found from the database catalogue at run time, so a table added
// later is covered without changing this package: every text or uuid column
// named tenant_id (or ending in _tenant_id), and every column with a foreign key
// to tenants(id). Values that look like the old id elsewhere (exact matches in
// other text columns, the id as a path segment, the old bucket in stored URLs,
// the id as a JSON string) are reported, not changed.
//
// Nothing printed contains secrets or personal data: only table and column
// names, counts, tenant ids and bucket names.
package tenantmove

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PreOnboarding is the registration number the onboarding backfill writes for
// tenants that existed before onboarding (db/onboarding_backfill.go).
const PreOnboarding = "PRE-ONBOARDING"

var (
	ErrInvalidID     = errors.New("tenantmove: invalid tenant id")
	ErrNewInUse      = errors.New("tenantmove: the new tenant id already has data")
	ErrNothingToMove = errors.New("tenantmove: nothing is stored under the old tenant id")
	ErrAmbiguous     = errors.New("tenantmove: more than one tenant record matches the old id")
	ErrConflict      = errors.New("tenantmove: moving would break a unique constraint")
	ErrAppRunning    = errors.New("tenantmove: other database sessions are open; stop the application first")
	ErrNoStore       = errors.New("tenantmove: no file store configured (use SkipFiles only when the environment has no tenant files)")
	ErrFiles         = errors.New("tenantmove: file copy could not be verified")
	ErrVerify        = errors.New("tenantmove: rows still carry the old id after the update")
)

// States of a Report.
const (
	StateReady   = "ready"         // there is data to move and nothing blocks it
	StateDone    = "already moved" // nothing under the old id, data under the new id
	StateRefused = "refused"       // see Report.Problems
)

// Options configure Run.
type Options struct {
	OldID string
	NewID string
	// Apply makes the changes. Without it Run only reads and reports.
	Apply bool
	// Store is the object store holding tenant files. It may be nil only
	// with SkipFiles.
	Store ObjectStore
	// SkipFiles leaves object storage alone (for an environment without
	// tenant files). The report says so.
	SkipFiles bool
	// Out receives progress lines; nil discards them.
	Out io.Writer

	// beforeCommit runs inside the transaction just before commit (tests).
	beforeCommit func(tx *gorm.DB) error
}

// ColumnCount is one tenant column and how many rows hold each id.
type ColumnCount struct {
	Table, Column string
	Old           int64 // rows with the old id
	Record        int64 // rows with the tenant record's current id (see Report.RecordID)
	New           int64 // rows with the new id
	Moved         int64 // rows updated (apply only)
}

// Finding is a value that may refer to the old tenant but is not changed.
type Finding struct {
	Table, Column string
	What          string
	Rows          int64
}

// Report describes what a run found and, with Apply, what it did.
type Report struct {
	OldID, NewID         string
	OldBucket, NewBucket string
	ApplyRequested       bool // the run was asked to make changes
	Applied              bool // the database transaction committed in this run
	State                string
	Problems             []string // why the run was refused
	Notes                []string // things to know that do not block

	// RecordID is the tenants row's current id when a row matches the old id
	// (by id or, case-insensitively, by name) and its id is not the new id.
	// That row gets the new id, and rows keyed by its current id move too.
	RecordID        string
	RecordMatchedBy string // "id", "name" or ""
	NewRecordExists bool   // a tenants row already has the new id

	Columns     []ColumnCount
	OldRows     int64
	RecordRows  int64
	NewRows     int64
	ForeignKeys []string // "table.constraint", dropped and added back on apply

	// OnboardingDuplicate is set when both ids have an onboarding record and the
	// record id's one is the start-up backfill; it is removed on apply.
	OnboardingDuplicate bool
	Collisions          []string // unique indexes that would be broken
	RiverJobs           int64    // background jobs whose arguments name the tenant
	RiverJobsMoved      int64

	Findings      []Finding // not changed, for review
	NewIDUsage    []Finding // the new id already appears here
	OtherSessions int64     // database sessions by other roles

	Files FileReport
}

// Validate checks the two ids before anything is opened.
func Validate(oldID, newID string) error {
	if oldID == "" || strings.TrimSpace(oldID) != oldID {
		return fmt.Errorf("%w: the old id is empty or has spaces around it", ErrInvalidID)
	}
	u, err := uuid.Parse(newID)
	if err != nil || u.String() != newID || u == uuid.Nil {
		return fmt.Errorf("%w: the new id must be a UUID in lowercase 8-4-4-4-12 form", ErrInvalidID)
	}
	if strings.EqualFold(oldID, newID) {
		return fmt.Errorf("%w: the old and new ids are the same", ErrInvalidID)
	}
	return nil
}

// Run inspects and, with opts.Apply, moves the tenant. The report is filled
// as far as the run got, also when an error is returned.
func Run(ctx context.Context, db *gorm.DB, opts Options) (*Report, error) {
	rep := &Report{OldID: opts.OldID, NewID: opts.NewID, ApplyRequested: opts.Apply}
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	if err := Validate(opts.OldID, opts.NewID); err != nil {
		rep.State = StateRefused
		rep.Problems = append(rep.Problems, err.Error())
		return rep, err
	}
	if !opts.SkipFiles {
		ob, err1 := services.SanitizeBucketName(opts.OldID)
		nb, err2 := services.SanitizeBucketName(opts.NewID)
		if err1 != nil || err2 != nil {
			err := fmt.Errorf("%w: no valid bucket name for the old or new id", ErrInvalidID)
			rep.State = StateRefused
			rep.Problems = append(rep.Problems, err.Error())
			return rep, err
		}
		rep.OldBucket, rep.NewBucket = ob, nb
	}

	// 1. Read-only inspection.
	fmt.Fprintln(out, "Reading the database catalogue and counting rows...")
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET TRANSACTION READ ONLY").Error; err != nil {
			return err
		}
		_, err := inspect(tx, rep)
		return err
	})
	if err != nil {
		rep.State = StateRefused
		return rep, err
	}

	// 2. Files, read-only.
	if opts.SkipFiles {
		rep.Files.Skipped = true
		rep.Notes = append(rep.Notes, "Files were skipped: object storage was not checked or copied.")
	} else if opts.Store == nil {
		if opts.Apply {
			rep.State = StateRefused
			rep.Problems = append(rep.Problems, ErrNoStore.Error())
			return rep, ErrNoStore
		}
		rep.Notes = append(rep.Notes, "No file store configured: files were not checked.")
		rep.Files.Skipped = true
	} else {
		fmt.Fprintln(out, "Listing files...")
		if err := inspectFiles(ctx, opts.Store, rep); err != nil {
			rep.State = StateRefused
			return rep, err
		}
	}

	decideErr := decide(rep)
	if !opts.Apply || decideErr != nil {
		return rep, decideErr
	}

	// 3. Apply.
	if rep.OtherSessions > 0 {
		rep.State = StateRefused
		rep.Problems = append(rep.Problems, ErrAppRunning.Error())
		return rep, ErrAppRunning
	}
	if !rep.Files.Skipped {
		fmt.Fprintln(out, "Copying files to the new bucket (the old bucket is not changed)...")
		if err := copyFiles(ctx, opts.Store, rep, rep.State == StateDone); err != nil {
			return rep, err
		}
	}
	if rep.State == StateDone {
		fmt.Fprintln(out, "The database was already moved; files checked.")
		return rep, nil
	}

	fmt.Fprintln(out, "Updating the database in one transaction...")
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return applyDB(tx, rep, opts.beforeCommit)
	})
	if err != nil {
		rep.Problems = append(rep.Problems, "the database transaction was rolled back: "+err.Error())
		for i := range rep.Columns {
			rep.Columns[i].Moved = 0
		}
		rep.RiverJobsMoved = 0
		return rep, err
	}
	rep.Applied = true
	fmt.Fprintln(out, "Done.")
	return rep, nil
}

// decide sets rep.State from the counts and returns the refusal, if any.
func decide(rep *Report) error {
	newData := rep.NewRows > 0 || rep.NewRecordExists
	oldData := rep.OldRows > 0 || rep.RecordRows > 0
	var err error
	switch {
	case !oldData && newData:
		rep.State = StateDone
		return nil
	case newData || len(rep.NewIDUsage) > 0 || rep.Files.Foreign > 0:
		err = ErrNewInUse
		if rep.Files.Foreign > 0 {
			rep.Problems = append(rep.Problems, fmt.Sprintf("the new bucket already holds %d objects that are not in the old bucket", rep.Files.Foreign))
		}
	case !oldData:
		err = ErrNothingToMove
	case len(rep.Collisions) > 0:
		err = ErrConflict
	}
	if err != nil {
		rep.State = StateRefused
		rep.Problems = append(rep.Problems, err.Error())
		return err
	}
	rep.State = StateReady
	return nil
}
