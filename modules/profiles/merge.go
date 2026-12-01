package profiles

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Merge statuses.
const (
	MergeStatusMerged = "MERGED"
	MergeStatusUndone = "UNDONE"
)

// rowState is the captured value of selected columns of one row, as text
// (nil for NULL). Capturing everything as canonical text keeps snapshots exact.
type rowState map[string]*string

// RowChange is one row that a merge modified: its state before and after.
type RowChange struct {
	Table  string   `json:"table"`
	ID     string   `json:"id"`
	Before rowState `json:"before"`
	After  rowState `json:"after"`
}

// MergeSnapshot is stored with every merge and holds everything undo needs.
type MergeSnapshot struct {
	Version      int             `json:"version"`
	EntityType   string          `json:"entity_type"`
	Survivor     json.RawMessage `json:"survivor"` // survivor row before the merge
	Merged       json.RawMessage `json:"merged"`   // merged row before the merge
	SurvivorHash string          `json:"survivor_hash"`
	HashCols     []string        `json:"hash_cols,omitempty"` // version 2: the columns the hashes cover
	MergedAfter  string          `json:"merged_after"`        // merged row updated_at after the merge
	Changes      []RowChange     `json:"changes"`
	Created      []string        `json:"created_interaction_ids"`
	CreatedFV    []string        `json:"created_field_value_ids,omitempty"` // provenance rows the merge wrote
	Counts       map[string]int  `json:"counts"`
}

// table column kinds used by capture/restore. Only these columns are ever touched.
type colKind int

const (
	kUUID colKind = iota
	kBool
	kTime
)

var colKinds = map[string]colKind{
	"contact_id": kUUID, "account_id": kUUID, "entity_id": kUUID, "head_contact_id": kUUID, "parent_account_id": kUUID,
	"is_primary": kBool, "is_current": kBool, "deleted_at": kTime, "updated_at": kTime,
}

func selectExpr(col string) string {
	switch colKinds[col] {
	case kTime:
		return fmt.Sprintf(`to_char(%[1]s AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS %[1]s`, col)
	default:
		return fmt.Sprintf("%[1]s::text AS %[1]s", col)
	}
}

func castExpr(col string) string {
	switch colKinds[col] {
	case kUUID:
		return "?::uuid"
	case kBool:
		return "?::boolean"
	default:
		return "?::timestamptz"
	}
}

// capture reads cols (plus updated_at) of the rows matching where, keyed by id.
func capture(tx *gorm.DB, table, where string, args []interface{}, cols []string) (map[string]rowState, error) {
	sel := []string{"id::text AS id", selectExpr("updated_at")}
	all := append([]string{"updated_at"}, cols...)
	for _, c := range cols {
		sel = append(sel, selectExpr(c))
	}
	var recs []map[string]interface{}
	if err := clean(tx).Table(table).Select(strings.Join(sel, ", ")).Where(where, args...).Find(&recs).Error; err != nil {
		return nil, err
	}
	out := map[string]rowState{}
	for _, r := range recs {
		st := rowState{}
		for _, c := range all {
			if v, ok := r[c]; ok && v != nil {
				s := fmt.Sprint(v)
				st[c] = &s
			} else {
				st[c] = nil
			}
		}
		out[fmt.Sprint(r["id"])] = st
	}
	return out, nil
}

// scope describes rows a merge may touch.
type scope struct {
	table string
	where string
	args  []interface{}
	cols  []string
}

type captured struct {
	scope
	rows map[string]rowState
}

func captureAll(tx *gorm.DB, scopes []scope) ([]captured, error) {
	out := make([]captured, len(scopes))
	for i, s := range scopes {
		rows, err := capture(tx, s.table, s.where, s.args, s.cols)
		if err != nil {
			return nil, err
		}
		out[i] = captured{scope: s, rows: rows}
	}
	return out, nil
}

func equalState(a, b rowState) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || (av == nil) != (bv == nil) || (av != nil && *av != *bv) {
			return false
		}
	}
	return true
}

// diffChanges returns the rows whose captured state differs before vs after.
func diffChanges(before []captured, after []captured) []RowChange {
	var out []RowChange
	for i, b := range before {
		for id, bs := range b.rows {
			as, ok := after[i].rows[id]
			if !ok || !equalState(bs, as) {
				out = append(out, RowChange{Table: b.table, ID: id, Before: bs, After: as})
			}
		}
	}
	return out
}

func restoreRow(tx *gorm.DB, tenantID string, ch RowChange) error {
	sets := []string{}
	args := []interface{}{}
	for col, v := range ch.Before {
		sets = append(sets, col+" = "+castExpr(col))
		if v == nil {
			args = append(args, nil)
		} else {
			args = append(args, *v)
		}
	}
	args = append(args, tenantID, ch.ID)
	return clean(tx).Exec(fmt.Sprintf("UPDATE %s SET %s WHERE tenant_id = ? AND id = ?::uuid", ch.Table, strings.Join(sets, ", ")), args...).Error
}

func currentMatches(tx *gorm.DB, tenantID string, ch RowChange) (bool, error) {
	cols := []string{}
	for c := range ch.After {
		if c != "updated_at" {
			cols = append(cols, c)
		}
	}
	rows, err := capture(tx, ch.Table, "tenant_id = ? AND id = ?::uuid", []interface{}{tenantID, ch.ID}, cols)
	if err != nil {
		return false, err
	}
	cur, ok := rows[ch.ID]
	if !ok {
		return false, nil
	}
	return equalState(cur, ch.After), nil
}

func microNow() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

func hashJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// MergeDTO describes a merge.
type MergeDTO struct {
	ID         string          `json:"id"`
	EntityType string          `json:"entity_type"`
	SurvivorID string          `json:"survivor_id"`
	MergedID   string          `json:"merged_id"`
	Status     string          `json:"status"`
	MergedAt   time.Time       `json:"merged_at"`
	UndoneAt   *time.Time      `json:"undone_at"`
	Counts     map[string]int  `json:"counts"`
	Snapshot   json.RawMessage `json:"snapshot,omitempty"`
	Masked     bool            `json:"sensitive_masked"`
}

func mergeDTO(m *models.ProfileMerge, actor Actor, withSnapshot bool) MergeDTO {
	var snap MergeSnapshot
	_ = json.Unmarshal([]byte(m.Snapshot), &snap)
	d := MergeDTO{
		ID: m.ID.String(), EntityType: m.EntityType, SurvivorID: m.SurvivorID.String(), MergedID: m.MergedID.String(),
		Status: m.Status, MergedAt: m.MergedAt, UndoneAt: m.UndoneAt, Counts: snap.Counts, Masked: actor.Masked(),
	}
	if withSnapshot {
		raw := m.Snapshot
		if actor.Masked() {
			raw = MaskSnapshotJSON(raw)
		}
		d.Snapshot = json.RawMessage(raw)
	}
	return d
}

// MergePeople merges person mergedID into survivorID, atomically.
func MergePeople(db *gorm.DB, actor Actor, survivorID, mergedID uuid.UUID) (*MergeDTO, error) {
	return doMerge(db, actor, EntityPerson, survivorID, mergedID)
}

// MergeCompanies merges company mergedID into survivorID, atomically.
func MergeCompanies(db *gorm.DB, actor Actor, survivorID, mergedID uuid.UUID) (*MergeDTO, error) {
	return doMerge(db, actor, EntityCompany, survivorID, mergedID)
}

func doMerge(db *gorm.DB, actor Actor, entityType string, sID, mID uuid.UUID) (*MergeDTO, error) {
	if sID == mID {
		return nil, invalid("choose two different records to merge")
	}
	var dto *MergeDTO
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		var m *models.ProfileMerge
		var err error
		if entityType == EntityPerson {
			m, err = mergePersonTx(tx, actor, sID, mID)
		} else {
			m, err = mergeCompanyTx(tx, actor, sID, mID)
		}
		if err != nil {
			return err
		}
		d := mergeDTO(m, actor, false)
		dto = &d
		return audit(tx, actor, "PROFILE_MERGE", "profiles", sID, map[string]interface{}{
			"merge_id": m.ID.String(), "entity_type": entityType, "merged_id": mID.String(), "counts": d.Counts,
		})
	})
	return dto, err
}

// ---- field combination helpers ----

func blankOrDefault(v string, defaults ...string) bool {
	v = strings.TrimSpace(v)
	if v == "" || v == "[]" {
		return true
	}
	for _, d := range defaults {
		if v == d {
			return true
		}
	}
	return false
}

// fillBlank sets *dst from src when dst is blank (or a default value) and
// reports whether it did.
func fillBlank(dst *string, src string, defaults ...string) bool {
	if blankOrDefault(*dst, defaults...) && !blankOrDefault(src, defaults...) {
		*dst = src
		return true
	}
	return false
}

// takeValue is fillBlank that also lets a confirmed value of the merged record
// replace the survivor's AI suggestion for the same field: a confirmed value
// always beats an AI one. It reports whether dst changed.
func takeValue(tx *gorm.DB, tenantID, entityType string, sID, mID uuid.UUID, field string, dst *string, src string, defaults ...string) bool {
	if fillBlank(dst, src, defaults...) {
		return true
	}
	if blankOrDefault(src, defaults...) || strings.TrimSpace(*dst) == strings.TrimSpace(src) {
		return false
	}
	sc := currentState(tx, tenantID, entityType, sID, field, *dst)
	mc := currentState(tx, tenantID, entityType, mID, field, src)
	if sc.HasValue && sc.Status == StatusAISuggested && mc.HasValue && mc.Status == StatusConfirmed {
		*dst = src
		return true
	}
	return false
}

func appendText(dst *string, src string) bool {
	d, s := strings.TrimSpace(*dst), strings.TrimSpace(src)
	if s == "" || d == s {
		return false
	}
	if d == "" {
		*dst = s
		return true
	}
	if strings.Contains(d, s) {
		return false
	}
	*dst = d + "\n---\n" + s
	return true
}

func unionLists(dst *string, src string) bool {
	merged := toJSONList(append(jsonList(*dst), jsonList(src)...))
	if merged == toJSONList(jsonList(*dst)) {
		return false
	}
	*dst = merged
	return true
}

// ---- person merge ----

func mergePersonTx(tx *gorm.DB, actor Actor, sID, mID uuid.UUID) (*models.ProfileMerge, error) {
	// lock in id order so concurrent merges of the same pair cannot deadlock
	first, second := sID, mID
	if strings.Compare(first.String(), second.String()) > 0 {
		first, second = second, first
	}
	if _, err := loadContact(tx, actor.TenantID, first, true); err != nil {
		return nil, err
	}
	if _, err := loadContact(tx, actor.TenantID, second, true); err != nil {
		return nil, err
	}
	s, _ := loadContact(tx, actor.TenantID, sID, false)
	m, _ := loadContact(tx, actor.TenantID, mID, false)

	ids := []interface{}{actor.TenantID, []uuid.UUID{sID, mID}}
	scopes := []scope{
		{"person_company_links", "tenant_id = ? AND contact_id IN ?", ids, []string{"contact_id", "is_primary", "deleted_at"}},
		{"profile_interactions", "tenant_id = ? AND contact_id IN ?", ids, []string{"contact_id"}},
		{"profile_field_values", "tenant_id = ? AND entity_type = 'PERSON' AND entity_id IN ?", ids, []string{"entity_id", "is_current"}},
		{"business_units", "tenant_id = ? AND head_contact_id IN ?", ids, []string{"head_contact_id"}},
	}
	// CaptureIQ rows that point at the person (the tables exist once CaptureIQ has migrated)
	captureTables := []string{}
	for _, t := range []string{"lead_signals", "captures", "contract_signers", "deal_contacts"} {
		if tx.Migrator().HasTable(t) {
			captureTables = append(captureTables, t)
			scopes = append(scopes, scope{t, "tenant_id = ? AND contact_id IN ?", ids, []string{"contact_id"}})
		}
	}
	before, err := captureAll(tx, scopes)
	if err != nil {
		return nil, err
	}
	sBefore, err := rowJSON(tx, "contacts", actor.TenantID, sID)
	if err != nil {
		return nil, err
	}
	mBefore, err := rowJSON(tx, "contacts", actor.TenantID, mID)
	if err != nil {
		return nil, err
	}
	now := microNow()
	nowTx := clean(tx).Session(&gorm.Session{NowFunc: func() time.Time { return now }})

	// fill the survivor's blanks from the merged record
	filled := map[string]bool{}
	mark := func(name string, did bool) {
		if did {
			filled[name] = true
		}
	}
	mark("title", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "title", &s.JobTitle, m.JobTitle))
	mark("department", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "department", &s.Department, m.Department))
	mark("seniority", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "seniority", &s.Seniority, m.Seniority, "STAFF"))
	mark("buying_role", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "buying_role", &s.BuyingRole, m.BuyingRole, "USER"))
	mark("email", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "email", &s.Email, m.Email))
	mark("phone", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "phone", &s.Phone, m.Phone))
	mark("mobile", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "mobile", &s.Mobile, m.Mobile))
	mark("linkedin_url", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "linkedin_url", &s.LinkedInURL, m.LinkedInURL))
	mark("preferred_channel", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "preferred_channel", &s.PreferredChannel, m.PreferredChannel))
	mark("consent_status", takeValue(tx, actor.TenantID, EntityPerson, sID, mID, "consent_status", &s.ConsentStatus, m.ConsentStatus, "UNKNOWN"))
	mark("interests", unionLists(&s.Interests, m.Interests))
	mark("stated_needs", appendText(&s.StatedNeeds, m.StatedNeeds))
	mark("commitments", appendText(&s.Commitments, m.Commitments))
	mark("notes", appendText(&s.Notes, m.Notes))
	if s.AccountID == nil {
		s.AccountID = m.AccountID
	}
	recomputeContact(s)
	if err := nowTx.Save(s).Error; err != nil {
		return nil, err
	}
	var createdFV []string

	// move related rows
	counts := map[string]int{}
	run := func(key string, r *gorm.DB) error {
		if r.Error != nil {
			return r.Error
		}
		counts[key] = int(r.RowsAffected)
		return nil
	}
	// active links to a company the survivor is already active at are dropped (restorable)
	if err := run("links_merged_duplicates", clean(tx).Exec(`UPDATE person_company_links m SET deleted_at = ?, updated_at = ?
		WHERE m.tenant_id = ? AND m.contact_id = ? AND m.deleted_at IS NULL AND m.end_date IS NULL
		AND EXISTS (SELECT 1 FROM person_company_links s WHERE s.tenant_id = m.tenant_id AND s.contact_id = ? AND s.account_id = m.account_id AND s.deleted_at IS NULL AND s.end_date IS NULL)`,
		now, now, actor.TenantID, mID, sID)); err != nil {
		return nil, err
	}
	if err := run("links", clean(tx).Exec("UPDATE person_company_links SET contact_id = ?, updated_at = ? WHERE tenant_id = ? AND contact_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("timeline", clean(tx).Exec("UPDATE profile_interactions SET contact_id = ?, updated_at = ? WHERE tenant_id = ? AND contact_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("field_sources", clean(tx).Exec("UPDATE profile_field_values SET entity_id = ?, updated_at = ? WHERE tenant_id = ? AND entity_type = 'PERSON' AND entity_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	for _, t := range captureTables {
		if err := run(t, clean(tx).Exec("UPDATE "+t+" SET contact_id = ?, updated_at = ? WHERE tenant_id = ? AND contact_id = ?", sID, now, actor.TenantID, mID)); err != nil {
			return nil, err
		}
	}
	if err := run("business_units", clean(tx).Exec("UPDATE business_units SET head_contact_id = ?, updated_at = ? WHERE tenant_id = ? AND head_contact_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	// the survivor's own current values win; the merged record's become alternatives
	if err := demoteDuplicateCurrents(tx, actor.TenantID, EntityPerson, sID, mID, filled, now); err != nil {
		return nil, err
	}
	for field, val := range map[string]string{"stated_needs": s.StatedNeeds, "commitments": s.Commitments, "notes": s.Notes, "interests": s.Interests} {
		if filled[field] {
			id, err := recordProvenance(tx, actor, EntityPerson, sID, field, val, SourceMerge, mID.String(), now)
			if err != nil {
				return nil, err
			}
			createdFV = append(createdFV, id.String())
		}
	}
	if err := syncPrimary(tx, actor.TenantID, sID); err != nil {
		return nil, err
	}

	// tombstone the merged record
	if err := clean(tx).Exec("UPDATE contacts SET merged_into_id = ?, deleted_at = ?, updated_at = ? WHERE tenant_id = ? AND id = ?", sID, now, now, actor.TenantID, mID).Error; err != nil {
		return nil, err
	}
	summary := "Merged " + fullName(m.FirstName, m.LastName) + " into this record"
	row, err := addInteractionTx(tx, actor, InteractionInput{ContactID: &sID, Kind: "MERGE", Summary: summary, OccurredAt: now})
	if err != nil {
		return nil, err
	}
	return finishMerge(tx, actor, EntityPerson, sID, mID, sBefore, mBefore, before, scopes, counts, []string{row.ID.String()}, createdFV, now)
}

func filledList(filled map[string]bool) []string {
	out := []string{"-"}
	for k, v := range filled {
		if v {
			out = append(out, k)
		}
	}
	return out
}

// demoteDuplicateCurrents leaves exactly one current value per field after rows
// moved onto the survivor. For fields the survivor already had a value for, the
// survivor's own current row stays current; for fields filled from the merged
// record, the merged record's current row stays current.
func demoteDuplicateCurrents(tx *gorm.DB, tenantID, entityType string, sID, mID uuid.UUID, filled map[string]bool, now time.Time) error {
	// rows that arrived from the merged record carry updated_at = now; the survivor's own do not
	if err := clean(tx).Exec(`UPDATE profile_field_values SET is_current = false
		WHERE tenant_id = ? AND entity_type = ? AND entity_id = ? AND is_current AND updated_at = ?
		AND field NOT IN ? AND EXISTS (SELECT 1 FROM profile_field_values o WHERE o.tenant_id = profile_field_values.tenant_id AND o.entity_type = profile_field_values.entity_type
			AND o.entity_id = profile_field_values.entity_id AND o.field = profile_field_values.field AND o.is_current AND o.updated_at <> ? AND o.deleted_at IS NULL)`,
		tenantID, entityType, sID, now, filledList(filled), now).Error; err != nil {
		return err
	}
	// fields filled from the merged record: its row becomes the only current one
	for f, did := range filled {
		if !did {
			continue
		}
		if err := clean(tx).Exec(`UPDATE profile_field_values SET is_current = false
			WHERE tenant_id = ? AND entity_type = ? AND entity_id = ? AND field = ? AND is_current AND updated_at <> ?
			AND EXISTS (SELECT 1 FROM profile_field_values o WHERE o.tenant_id = profile_field_values.tenant_id AND o.entity_type = profile_field_values.entity_type
				AND o.entity_id = profile_field_values.entity_id AND o.field = profile_field_values.field AND o.is_current AND o.updated_at = ? AND o.deleted_at IS NULL)`,
			tenantID, entityType, sID, f, now, now).Error; err != nil {
			return err
		}
	}
	return nil
}

func finishMerge(tx *gorm.DB, actor Actor, entityType string, sID, mID uuid.UUID, sBefore, mBefore string,
	before []captured, scopes []scope, counts map[string]int, created, createdFV []string, now time.Time) (*models.ProfileMerge, error) {
	after, err := captureAll(tx, scopes)
	if err != nil {
		return nil, err
	}
	table := "contacts"
	if entityType == EntityCompany {
		table = "accounts"
	}
	snap := MergeSnapshot{
		Version: 2, EntityType: entityType, Survivor: json.RawMessage(sBefore), Merged: json.RawMessage(mBefore),
		Changes: diffChanges(before, after), Created: created, CreatedFV: createdFV, Counts: counts,
	}
	var herr error
	snap.Version, snap.HashCols = 2, jsonKeys(sBefore)
	if snap.SurvivorHash, herr = canonRowHash(tx, table, actor.TenantID, sID, snap.HashCols, false); herr != nil {
		return nil, herr
	}
	if snap.MergedAfter, herr = canonRowHash(tx, table, actor.TenantID, mID, snap.HashCols, true); herr != nil {
		return nil, herr
	}
	raw, _ := json.Marshal(snap)
	rec := models.ProfileMerge{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		EntityType:      entityType, SurvivorID: sID, MergedID: mID, Status: MergeStatusMerged,
		Snapshot: string(raw), MergedAt: now, MergedBy: actor.UserID,
	}
	if err := clean(tx).Create(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// rowJSON returns a row (including soft-deleted ones) as JSON with every column.
func rowJSON(tx *gorm.DB, table, tenantID string, id uuid.UUID) (string, error) {
	var out string
	err := clean(tx).Raw("SELECT to_jsonb(t)::text FROM "+table+" t WHERE tenant_id = ? AND id = ?", tenantID, id).Scan(&out).Error
	if err == nil && out == "" {
		err = fmt.Errorf("%w: record not found", ErrNotFound)
	}
	return out, err
}

// rowHash fingerprints a row; stripUpdated ignores updated_at so that changes
// made without touching it (pointer updates) are still detected.
func rowHash(tx *gorm.DB, table, tenantID string, id uuid.UUID, stripUpdated bool) (string, error) {
	expr := "to_jsonb(t)"
	if stripUpdated {
		expr = "(to_jsonb(t) - 'updated_at')"
	}
	var out string
	err := clean(tx).Raw("SELECT md5("+expr+"::text) FROM "+table+" t WHERE tenant_id = ? AND id = ?", tenantID, id).Scan(&out).Error
	return out, err
}

func jsonKeys(js string) []string {
	var m map[string]json.RawMessage
	_ = json.Unmarshal([]byte(js), &m)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// canonVal makes a JSON value independent of the session time zone: any
// timestamp string is rewritten in UTC.
func canonVal(v interface{}) interface{} {
	if s, ok := v.(string); ok && len(s) >= 19 && s[4] == '-' && s[10] == 'T' {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-07", "2006-01-02T15:04:05.999999999"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC().Format("2006-01-02T15:04:05.000000Z")
			}
		}
	}
	return v
}

// canonRowHash fingerprints only the given columns of a row, in a canonical
// form. Columns added by later migrations and the session time zone cannot
// change it, so an undo is not refused after an upgrade.
func canonRowHash(tx *gorm.DB, table, tenantID string, id uuid.UUID, cols []string, withUpdated bool) (string, error) {
	var js string
	if err := clean(tx).Raw("SELECT to_jsonb(t)::text FROM "+table+" t WHERE tenant_id = ? AND id = ?", tenantID, id).Scan(&js).Error; err != nil {
		return "", err
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		return "", err
	}
	out := map[string]interface{}{}
	for _, c := range cols {
		if c == "updated_at" && !withUpdated {
			continue
		}
		out[c] = canonVal(m[c])
	}
	return hashJSON(out), nil
}

// restoreRowJSON writes every column of a row back from its JSON snapshot.
func restoreRowJSON(tx *gorm.DB, model interface{}, table, tenantID string, id uuid.UUID, js string) error {
	stmt := &gorm.Statement{DB: clean(tx)}
	if err := stmt.Parse(model); err != nil {
		return err
	}
	cols := stmt.Schema.DBNames
	list := strings.Join(cols, ", ")
	return clean(tx).Exec(fmt.Sprintf("UPDATE %s SET (%s) = (SELECT %s FROM jsonb_populate_record(NULL::%s, ?::jsonb)) WHERE tenant_id = ? AND id = ?",
		table, list, list, table), js, tenantID, id).Error
}

// ---- company merge ----

func mergeCompanyTx(tx *gorm.DB, actor Actor, sID, mID uuid.UUID) (*models.ProfileMerge, error) {
	first, second := sID, mID
	if strings.Compare(first.String(), second.String()) > 0 {
		first, second = second, first
	}
	if _, err := loadAccount(tx, actor.TenantID, first, true); err != nil {
		return nil, err
	}
	if _, err := loadAccount(tx, actor.TenantID, second, true); err != nil {
		return nil, err
	}
	s, _ := loadAccount(tx, actor.TenantID, sID, false)
	m, _ := loadAccount(tx, actor.TenantID, mID, false)

	pair := []uuid.UUID{sID, mID}
	scopes := []scope{
		{"person_company_links", "tenant_id = ? AND account_id IN ?", []interface{}{actor.TenantID, pair}, []string{"account_id", "is_primary", "deleted_at"}},
		{"contacts", "tenant_id = ? AND (account_id IN ? OR id IN (SELECT contact_id FROM person_company_links WHERE tenant_id = ? AND account_id IN ?))", []interface{}{actor.TenantID, pair, actor.TenantID, pair}, []string{"account_id"}},
		{"profile_interactions", "tenant_id = ? AND account_id IN ?", []interface{}{actor.TenantID, pair}, []string{"account_id"}},
		{"profile_field_values", "tenant_id = ? AND entity_type = 'COMPANY' AND entity_id IN ?", []interface{}{actor.TenantID, pair}, []string{"entity_id", "is_current"}},
		{"company_documents", "tenant_id = ? AND account_id IN ?", []interface{}{actor.TenantID, pair}, []string{"account_id", "deleted_at"}},
		{"business_units", "tenant_id = ? AND account_id IN ?", []interface{}{actor.TenantID, pair}, []string{"account_id"}},
		{"accounts", "tenant_id = ? AND id <> ? AND parent_account_id IN ?", []interface{}{actor.TenantID, sID, pair}, []string{"parent_account_id"}},
	}
	captureTables := []string{}
	for _, t := range []string{"lead_signals", "captures", "contracts", "deals"} {
		if tx.Migrator().HasTable(t) {
			captureTables = append(captureTables, t)
			scopes = append(scopes, scope{t, "tenant_id = ? AND account_id IN ?", []interface{}{actor.TenantID, pair}, []string{"account_id"}})
		}
	}
	before, err := captureAll(tx, scopes)
	if err != nil {
		return nil, err
	}
	sBefore, err := rowJSON(tx, "accounts", actor.TenantID, sID)
	if err != nil {
		return nil, err
	}
	mBefore, err := rowJSON(tx, "accounts", actor.TenantID, mID)
	if err != nil {
		return nil, err
	}
	now := microNow()
	nowTx := clean(tx).Session(&gorm.Session{NowFunc: func() time.Time { return now }})

	filled := map[string]bool{}
	mark := func(name string, did bool) {
		if did {
			filled[name] = true
		}
	}
	// the merged name and aliases stay findable as aliases of the survivor
	aliases := append(jsonList(s.Aliases), jsonList(m.Aliases)...)
	if NormalizeCompanyName(m.Name) != NormalizeCompanyName(s.Name) {
		aliases = append(aliases, m.Name)
	}
	newAliases := toJSONList(aliases)
	if newAliases != toJSONList(jsonList(s.Aliases)) {
		s.Aliases = newAliases
		filled["aliases"] = true
	}
	mark("legal_name", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "legal_name", &s.LegalName, m.LegalName))
	mark("website", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "website", &s.Website, m.Website))
	mark("domain", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "domain", &s.Domain, m.Domain))
	mark("industry", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "industry", &s.Industry, m.Industry))
	mark("size_band", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "size_band", &s.SizeBand, m.SizeBand))
	mark("address", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "address", &s.Address, m.Address))
	mark("district", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "district", &s.District, m.District))
	mark("province", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "province", &s.Province, m.Province))
	mark("country", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "country", &s.Country, m.Country))
	mark("phone", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "phone", &s.Phone, m.Phone))
	mark("email", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "email", &s.Email, m.Email))
	mark("registration_number", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "registration_number", &s.RegistrationNumber, m.RegistrationNumber))
	mark("tax_number", takeValue(tx, actor.TenantID, EntityCompany, sID, mID, "tax_number", &s.TaxNumber, m.TaxNumber))
	mark("notes", appendText(&s.Notes, m.Notes))
	mark("background_notes", appendText(&s.BackgroundNotes, m.BackgroundNotes))
	mark("reputation_notes", appendText(&s.ReputationNotes, m.ReputationNotes))
	sites := append(parseSites(s.Sites), parseSites(m.Sites)...)
	seen := map[string]bool{}
	uniq := []Site{}
	for _, st := range sites {
		k := strings.ToLower(st.Name + "|" + st.Address)
		if !seen[k] {
			seen[k] = true
			uniq = append(uniq, st)
		}
	}
	if j := sitesJSON(uniq); j != sitesJSON(parseSites(s.Sites)) {
		s.Sites = j
		filled["sites"] = true
	}
	if s.ParentAccountID != nil && *s.ParentAccountID == mID {
		s.ParentAccountID = nil
	}
	if s.ParentAccountID == nil && m.ParentAccountID != nil && *m.ParentAccountID != sID {
		s.ParentAccountID = m.ParentAccountID
	}
	recomputeAccount(s)
	if err := nowTx.Save(s).Error; err != nil {
		return nil, err
	}
	var createdFV []string

	counts := map[string]int{}
	run := func(key string, r *gorm.DB) error {
		if r.Error != nil {
			return r.Error
		}
		counts[key] = int(r.RowsAffected)
		return nil
	}
	if err := run("links_merged_duplicates", clean(tx).Exec(`UPDATE person_company_links m SET deleted_at = ?, updated_at = ?
		WHERE m.tenant_id = ? AND m.account_id = ? AND m.deleted_at IS NULL AND m.end_date IS NULL
		AND EXISTS (SELECT 1 FROM person_company_links s WHERE s.tenant_id = m.tenant_id AND s.contact_id = m.contact_id AND s.account_id = ? AND s.deleted_at IS NULL AND s.end_date IS NULL)`,
		now, now, actor.TenantID, mID, sID)); err != nil {
		return nil, err
	}
	if err := run("links", clean(tx).Exec("UPDATE person_company_links SET account_id = ?, updated_at = ? WHERE tenant_id = ? AND account_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("timeline", clean(tx).Exec("UPDATE profile_interactions SET account_id = ?, updated_at = ? WHERE tenant_id = ? AND account_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("field_sources", clean(tx).Exec("UPDATE profile_field_values SET entity_id = ?, updated_at = ? WHERE tenant_id = ? AND entity_type = 'COMPANY' AND entity_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("documents_merged_duplicates", clean(tx).Exec(`UPDATE company_documents m SET deleted_at = ?, updated_at = ?
		WHERE m.tenant_id = ? AND m.account_id = ? AND m.deleted_at IS NULL
		AND EXISTS (SELECT 1 FROM company_documents s WHERE s.tenant_id = m.tenant_id AND s.document_id = m.document_id AND s.account_id = ? AND s.deleted_at IS NULL)`,
		now, now, actor.TenantID, mID, sID)); err != nil {
		return nil, err
	}
	if err := run("documents", clean(tx).Exec("UPDATE company_documents SET account_id = ?, updated_at = ? WHERE tenant_id = ? AND account_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	for _, t := range captureTables {
		if err := run(t, clean(tx).Exec("UPDATE "+t+" SET account_id = ?, updated_at = ? WHERE tenant_id = ? AND account_id = ?", sID, now, actor.TenantID, mID)); err != nil {
			return nil, err
		}
	}
	if err := run("business_units", clean(tx).Exec("UPDATE business_units SET account_id = ?, updated_at = ? WHERE tenant_id = ? AND account_id = ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID)); err != nil {
		return nil, err
	}
	if err := run("child_companies", clean(tx).Exec("UPDATE accounts SET parent_account_id = ?, updated_at = ? WHERE tenant_id = ? AND parent_account_id = ? AND id <> ? AND deleted_at IS NULL", sID, now, actor.TenantID, mID, sID)); err != nil {
		return nil, err
	}
	if err := clean(tx).Exec("UPDATE contacts SET account_id = ? WHERE tenant_id = ? AND account_id = ?", sID, actor.TenantID, mID).Error; err != nil {
		return nil, err
	}
	// the survivor's own current values win; the merged record's become alternatives
	if err := demoteDuplicateCurrents(tx, actor.TenantID, EntityCompany, sID, mID, filled, now); err != nil {
		return nil, err
	}
	for field, val := range map[string]string{"notes": s.Notes, "background_notes": s.BackgroundNotes, "reputation_notes": s.ReputationNotes, "aliases": s.Aliases, "sites": s.Sites} {
		if filled[field] {
			id, err := recordProvenance(tx, actor, EntityCompany, sID, field, val, SourceMerge, mID.String(), now)
			if err != nil {
				return nil, err
			}
			createdFV = append(createdFV, id.String())
		}
	}
	// one primary link per person again (an ended duplicate may have held the flag)
	var affected []uuid.UUID
	clean(tx).Model(&models.PersonCompanyLink{}).Where("tenant_id = ? AND account_id = ? AND deleted_at IS NULL", actor.TenantID, sID).Distinct().Pluck("contact_id", &affected)
	for _, cid := range affected {
		if err := syncPrimary(tx, actor.TenantID, cid); err != nil {
			return nil, err
		}
	}

	if err := clean(tx).Exec("UPDATE accounts SET merged_into_id = ?, deleted_at = ?, updated_at = ? WHERE tenant_id = ? AND id = ?", sID, now, now, actor.TenantID, mID).Error; err != nil {
		return nil, err
	}
	row, err := addInteractionTx(tx, actor, InteractionInput{AccountID: &sID, Kind: "MERGE", Summary: "Merged " + m.Name + " into this record", OccurredAt: now})
	if err != nil {
		return nil, err
	}
	return finishMerge(tx, actor, EntityCompany, sID, mID, sBefore, mBefore, before, scopes, counts, []string{row.ID.String()}, createdFV, now)
}

// ---- undo ----

// UndoMerge reverses a merge, restoring both records and everything that moved.
// It refuses, with a clear message, when later changes would be lost or the
// restored state could not be exact.
func UndoMerge(db *gorm.DB, actor Actor, mergeID uuid.UUID) (*MergeDTO, error) {
	var dto *MergeDTO
	// find the entity type first to take the right advisory lock
	var probe models.ProfileMerge
	if err := clean(db).Where("tenant_id = ? AND id = ?", actor.TenantID, mergeID).First(&probe).Error; err != nil {
		return nil, fmt.Errorf("%w: merge not found", ErrNotFound)
	}
	err := inTx(db, actor.TenantID, lockBoth, func(tx *gorm.DB) error {
		var rec models.ProfileMerge
		if err := lockForUpdate(clean(tx)).Where("tenant_id = ? AND id = ?", actor.TenantID, mergeID).First(&rec).Error; err != nil {
			return fmt.Errorf("%w: merge not found", ErrNotFound)
		}
		if rec.Status != MergeStatusMerged {
			return fmt.Errorf("%w: this merge has already been undone", ErrUnsafeUndo)
		}
		var snap MergeSnapshot
		if err := json.Unmarshal([]byte(rec.Snapshot), &snap); err != nil {
			return fmt.Errorf("%w: the merge snapshot is unreadable", ErrUnsafeUndo)
		}
		if err := verifyUndoSafe(tx, actor.TenantID, &rec, &snap); err != nil {
			return err
		}
		// restore survivor and merged rows exactly
		table, model := "contacts", interface{}(&models.Contact{})
		if rec.EntityType == EntityCompany {
			table, model = "accounts", &models.Account{}
		}
		if err := restoreRowJSON(tx, model, table, actor.TenantID, rec.SurvivorID, string(snap.Survivor)); err != nil {
			return err
		}
		if err := restoreRowJSON(tx, model, table, actor.TenantID, rec.MergedID, string(snap.Merged)); err != nil {
			return err
		}
		for _, ch := range snap.Changes {
			if err := restoreRow(tx, actor.TenantID, ch); err != nil {
				return err
			}
		}
		if len(snap.CreatedFV) > 0 {
			if err := clean(tx).Unscoped().Where("tenant_id = ? AND id IN ?", actor.TenantID, snap.CreatedFV).Delete(&models.ProfileFieldValue{}).Error; err != nil {
				return err
			}
		}
		if len(snap.Created) > 0 {
			if err := clean(tx).Unscoped().Where("tenant_id = ? AND id IN ?", actor.TenantID, snap.Created).Delete(&models.ProfileInteraction{}).Error; err != nil {
				return err
			}
		}
		now := time.Now()
		u := actor.UserID
		if err := clean(tx).Model(&rec).Updates(map[string]interface{}{"status": MergeStatusUndone, "undone_at": now, "undone_by": &u}).Error; err != nil {
			return err
		}
		rec.Status, rec.UndoneAt = MergeStatusUndone, &now
		d := mergeDTO(&rec, actor, false)
		dto = &d
		return audit(tx, actor, "PROFILE_MERGE_UNDO", "profiles", rec.SurvivorID, map[string]interface{}{
			"merge_id": rec.ID.String(), "entity_type": rec.EntityType, "merged_id": rec.MergedID.String(),
		})
	})
	return dto, err
}

func unsafe(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrUnsafeUndo, fmt.Sprintf(format, args...))
}

func verifyUndoSafe(tx *gorm.DB, tenantID string, rec *models.ProfileMerge, snap *MergeSnapshot) error {
	table, noun := "contacts", "person"
	if rec.EntityType == EntityCompany {
		table, noun = "accounts", "company"
	}
	type state struct {
		Deleted bool
		Merged  *uuid.UUID
	}
	var exists int64
	clean(tx).Raw("SELECT COUNT(*) FROM "+table+" WHERE tenant_id = ? AND id = ?", tenantID, rec.SurvivorID).Scan(&exists)
	if exists == 0 {
		return unsafe("the surviving record no longer exists")
	}
	var st state
	if err := clean(tx).Raw("SELECT deleted_at IS NOT NULL AS deleted, merged_into_id AS merged FROM "+table+" WHERE tenant_id = ? AND id = ?", tenantID, rec.SurvivorID).Scan(&st).Error; err != nil {
		return err
	}
	if st.Deleted || st.Merged != nil {
		return unsafe("the surviving %s has since been merged into another record or removed. Undo that change first", noun)
	}
	hashOf := func(id uuid.UUID, withUpdated bool) (string, error) {
		if snap.Version >= 2 {
			return canonRowHash(tx, table, tenantID, id, snap.HashCols, withUpdated)
		}
		return rowHash(tx, table, tenantID, id, !withUpdated)
	}
	if h, err := hashOf(rec.SurvivorID, false); err != nil || h != snap.SurvivorHash {
		return unsafe("the surviving %s was edited after the merge, so undoing it would overwrite those edits", noun)
	}
	var ms state
	clean(tx).Raw("SELECT deleted_at IS NOT NULL AS deleted, merged_into_id AS merged FROM "+table+" WHERE tenant_id = ? AND id = ?", tenantID, rec.MergedID).Scan(&ms)
	if !ms.Deleted || ms.Merged == nil || *ms.Merged != rec.SurvivorID {
		return unsafe("the merged %s was changed after the merge", noun)
	}
	if h, err := hashOf(rec.MergedID, true); err != nil || h != snap.MergedAfter {
		return unsafe("the merged %s was changed after the merge", noun)
	}
	// values confirmed or suggested on the survivor after the merge would be erased by an undo
	var newer int64
	if err := clean(tx).Model(&models.ProfileFieldValue{}).
		Where("tenant_id = ? AND entity_type = ? AND entity_id = ? AND created_at > ?", tenantID, rec.EntityType, rec.SurvivorID, rec.MergedAt).
		Count(&newer).Error; err != nil {
		return err
	}
	if newer > 0 {
		return unsafe("the surviving %s received new or confirmed values after the merge, so undoing it would lose them", noun)
	}
	for _, ch := range snap.Changes {
		ok, err := currentMatches(tx, tenantID, ch)
		if err != nil {
			return err
		}
		if !ok {
			return unsafe("records moved by this merge (%s) have been changed since", humanTable(ch.Table))
		}
	}
	return nil
}

func humanTable(t string) string {
	switch t {
	case "person_company_links":
		return "company links"
	case "profile_interactions":
		return "timeline entries"
	case "profile_field_values":
		return "field sources"
	case "company_documents":
		return "documents"
	case "business_units":
		return "business units"
	case "lead_signals":
		return "lead signals"
	case "captures":
		return "captures"
	case "contracts":
		return "contracts"
	case "contract_signers":
		return "contract signers"
	case "contacts":
		return "people"
	case "accounts":
		return "child companies"
	}
	return t
}

// GetMerge returns one merge with its (masked when needed) snapshot.
func GetMerge(db *gorm.DB, actor Actor, id uuid.UUID) (*MergeDTO, error) {
	var rec models.ProfileMerge
	if err := clean(db).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&rec).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: merge not found", ErrNotFound)
		}
		return nil, err
	}
	d := mergeDTO(&rec, actor, true)
	return &d, nil
}

// ListMerges returns recent merges, optionally for one record.
func ListMerges(db *gorm.DB, actor Actor, entityType string, entityID *uuid.UUID, page, pageSize int) (*Page, error) {
	page, size, offset := pageArgs(page, pageSize)
	q := clean(db).Model(&models.ProfileMerge{}).Where("tenant_id = ?", actor.TenantID)
	if entityType != "" {
		q = q.Where("entity_type = ?", entityType)
	}
	if entityID != nil {
		q = q.Where("survivor_id = ? OR merged_id = ?", *entityID, *entityID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.ProfileMerge
	if err := q.Order("merged_at DESC").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]MergeDTO, len(rows))
	for i := range rows {
		items[i] = mergeDTO(&rows[i], actor, false)
	}
	return &Page{Items: items, Total: total, Page: page, PageSize: size}, nil
}
