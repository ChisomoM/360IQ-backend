package tenantmove

import (
	"fmt"
	"io"
)

// Write prints the report for a person. It holds no secrets or personal data.
func (r *Report) Write(w io.Writer) {
	p := func(format string, a ...interface{}) { fmt.Fprintf(w, format+"\n", a...) }
	p("Tenant move: old id %q to new id %q", r.OldID, r.NewID)
	switch {
	case r.Applied:
		p("Mode: apply. The database changes below were made.")
	case r.ApplyRequested:
		p("Mode: apply. No database changes were made in this run.")
	default:
		p("Mode: dry run. Nothing was changed. Add -apply to make the changes.")
	}
	p("State: %s", r.State)

	switch {
	case r.RecordID != "":
		p("Tenant record: found by %s, current id %s; it gets the new id.", r.RecordMatchedBy, r.RecordID)
	case r.NewRecordExists:
		p("Tenant record: already has the new id.")
	default:
		p("Tenant record: none found.")
	}

	p("")
	p("Tenant columns (rows with the old id / with the tenant record id / with the new id%s):", movedHeader(r.Applied))
	var cols int
	for _, c := range r.Columns {
		if c.Old == 0 && c.Record == 0 && c.New == 0 && c.Moved == 0 {
			continue
		}
		cols++
		if r.Applied {
			p("  %-50s %6d %6d %6d %6d", c.Table+"."+c.Column, c.Old, c.Record, c.New, c.Moved)
		} else {
			p("  %-50s %6d %6d %6d", c.Table+"."+c.Column, c.Old, c.Record, c.New)
		}
	}
	p("  %d tenant columns found in the catalogue, %d with rows; totals %d / %d / %d", len(r.Columns), cols, r.OldRows, r.RecordRows, r.NewRows)
	p("Foreign keys dropped and added back in the transaction: %d", len(r.ForeignKeys))
	for _, fk := range r.ForeignKeys {
		p("  %s", fk)
	}
	if r.RiverJobs > 0 || r.RiverJobsMoved > 0 {
		p("Background jobs naming the tenant: %d (updated: %d)", r.RiverJobs, r.RiverJobsMoved)
	}
	if r.OnboardingDuplicate {
		p("Onboarding: both ids have a record; the tenant record id's start-up record (%s) is removed and the old id's record is kept.", PreOnboarding)
	}
	for _, c := range r.Collisions {
		p("Unique clash: %s", c)
	}

	p("")
	if r.Files.Skipped {
		p("Files: skipped.")
	} else {
		f := r.Files
		p("Files: old bucket %q %s, %d objects, %d bytes", r.OldBucket, existsWord(f.OldExists), f.OldObjects, f.OldBytes)
		p("       new bucket %q %s, %d objects, %d bytes (%d already copied, %d not from the old bucket)", r.NewBucket, existsWord(f.NewExists), f.NewObjects, f.NewBytes, f.Present, f.Foreign)
		if r.Applied || f.Copied > 0 || f.Verified {
			p("       copied now: %d; every old object present with the same size: %v", f.Copied, f.Verified)
		}
	}

	if len(r.Findings) > 0 {
		p("")
		p("Not changed, please review (values elsewhere that may refer to the old tenant):")
		for _, f := range r.Findings {
			p("  %s.%s %s: %d rows", f.Table, f.Column, f.What, f.Rows)
		}
	}
	if len(r.NewIDUsage) > 0 {
		p("")
		p("The new id already appears here:")
		for _, f := range r.NewIDUsage {
			p("  %s.%s %s: %d rows", f.Table, f.Column, f.What, f.Rows)
		}
	}
	p("")
	p("Database sessions open by other roles: %d", r.OtherSessions)
	for _, n := range r.Notes {
		p("Note: %s", n)
	}
	for _, pr := range r.Problems {
		p("Problem: %s", pr)
	}
}

func movedHeader(applied bool) string {
	if applied {
		return " / updated"
	}
	return ""
}

func existsWord(ok bool) string {
	if ok {
		return "exists"
	}
	return "does not exist"
}
