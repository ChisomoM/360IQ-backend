package captures_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"backend/external/clients"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/profiles"

	"github.com/google/uuid"
)

// H1: a late AI result must not resurrect a rejected capture.
func TestLateAIResultCannotResurrectRejectedCapture(t *testing.T) {
	e := newEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	e.ai.Text = func(string) (string, error) {
		close(started)
		<-release
		return `{"fields":[{"key":"person_first_name","value":"Late","confidence":0.9}]}`, nil
	}
	done := make(chan struct{})
	go func() {
		e.svc.Submit(e.db, e.sales, captures.CreateInput{Method: captures.MethodNote, ClientKey: key(), Text: "met someone"})
		close(done)
	}()
	<-started
	var row models.Capture
	if err := e.db.Where("status = ?", captures.StatusProcessing).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reject(e.db, e.sales, row.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	got := e.reload(&row)
	if got.Status != captures.StatusRejected || got.Extraction != "" || got.RawText != "" {
		t.Fatalf("rejected capture was changed by the late result: status=%s extraction=%q", got.Status, got.Extraction)
	}
}

// H1: a result from an earlier attempt must not overwrite a newer attempt.
func TestLateResultFromSupersededAttemptIsDiscarded(t *testing.T) {
	e := newEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	e.ai.Text = func(string) (string, error) {
		close(started)
		<-release
		return `{"fields":[{"key":"person_first_name","value":"Old","confidence":0.9}]}`, nil
	}
	done := make(chan struct{})
	go func() {
		e.svc.Submit(e.db, e.sales, captures.CreateInput{Method: captures.MethodNote, ClientKey: key(), Text: "met someone"})
		close(done)
	}()
	<-started
	var row models.Capture
	e.db.Where("status = ?", captures.StatusProcessing).First(&row)
	// reaped and retried: a newer attempt now owns the capture
	e.db.Model(&models.Capture{}).Where("id = ?", row.ID).Update("ai_attempts", 2)
	close(release)
	<-done
	got := e.reload(&row)
	if got.Status != captures.StatusProcessing || got.Extraction != "" {
		t.Fatalf("stale attempt wrote its result: status=%s", got.Status)
	}
}

// H7: a retry is never acknowledged for a capture whose file was not stored.
func TestRetryNeverAcknowledgesCaptureWithoutItsFile(t *testing.T) {
	e := newEnv(t)
	k := key()
	in := captures.CreateInput{Method: captures.MethodCard, ClientKey: k, Data: jpegBytes, DeclaredMIME: "image/jpeg"}
	e.store.PutErr = errors.New("minio down")
	if _, err := e.svc.Submit(e.db, e.sales, in); !errors.Is(err, captures.ErrUnavailable) {
		t.Fatalf("want unavailable, got %v", err)
	}
	if e.count(&models.Capture{}, "client_key = ?", k) != 0 {
		t.Fatal("no row may exist without its file")
	}
	e.store.PutErr = nil
	c, err := e.svc.Submit(e.db, e.sales, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Get(context.Background(), e.reload(c).MediaKey); err != nil {
		t.Fatalf("an acknowledged capture must have its file: %v", err)
	}
	c2, err := e.svc.Submit(e.db, e.sales, in)
	if err != nil || c2.ID != c.ID || e.store.Count() != 1 {
		t.Fatalf("retry: %v files=%d", err, e.store.Count())
	}
}

// M10: the same client key with different content is a conflict.
func TestSameClientKeyDifferentContentIsConflict(t *testing.T) {
	e := newEnv(t)
	k := key()
	if _, err := e.svc.Submit(e.db, e.sales, captures.CreateInput{Method: captures.MethodNote, ClientKey: k, Text: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Submit(e.db, e.sales, captures.CreateInput{Method: captures.MethodNote, ClientKey: k, Text: "first"}); err != nil {
		t.Fatalf("identical retry must succeed: %v", err)
	}
	_, err := e.svc.Submit(e.db, e.sales, captures.CreateInput{Method: captures.MethodNote, ClientKey: k, Text: "something else entirely"})
	if !errors.Is(err, captures.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
}

// L7: files with no capture are cleaned, files of captures never are.
func TestOrphanBlobsArePurged(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.card(e.sales)
	e.store.Put(ctx, "captures/tenant-a/orphan.jpg", "image/jpeg", jpegBytes)
	e.store.Modified["captures/tenant-a/orphan.jpg"] = e.now.Add(-48 * time.Hour)
	e.store.Put(ctx, "captures/tenant-a/fresh.jpg", "image/jpeg", jpegBytes) // may still get its row
	if n := e.svc.PurgeOrphanBlobs(e.db); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if ok, _ := e.store.Exists(ctx, e.reload(c).MediaKey); !ok {
		t.Error("a capture's file was removed")
	}
	if ok, _ := e.store.Exists(ctx, "captures/tenant-a/fresh.jpg"); !ok {
		t.Error("a fresh file was removed")
	}
}

// H8: playback is authorised and a typed transcript finishes a failed recording.
func TestFailedRecordingCanBePlayedAndTranscribedByHand(t *testing.T) {
	e := newEnv(t)
	e.ai.Media = func(clients.MediaRequest) (string, error) { return "", errors.New("down") }
	c := e.voice(e.sales)
	if data, mime, err := e.svc.Media(e.db, e.sales, c, captures.MediaAudio); err != nil || len(data) == 0 || !strings.HasPrefix(mime, "audio/") {
		t.Fatalf("owner playback: %v", err)
	}
	if _, _, err := e.svc.Media(e.db, e.other, c, captures.MediaAudio); err == nil {
		t.Error("another tenant must not hear it")
	}
	if _, err := e.svc.SetTranscript(e.db, e.other, c.ID, "x"); err == nil {
		t.Error("another tenant cannot set a transcript")
	}
	e.svc.LLM = nil
	out, err := e.svc.SetTranscript(e.db, e.sales, c.ID, "Met Tendai Zulu\nNeeds 5 pumps")
	if err != nil {
		t.Fatal(err)
	}
	if e.store.Count() != 0 || out.RawText == "" {
		t.Errorf("transcript saved and recording removed: files=%d", e.store.Count())
	}
}

func TestVoiceUnavailableWithoutAudioProvider(t *testing.T) {
	e := newEnv(t)
	if !e.svc.VoiceAvailable() {
		t.Error("fake AI with store is voice capable")
	}
	e.svc.STT = nil
	if e.svc.VoiceAvailable() {
		t.Error("no transcriber means no voice")
	}
}

// H10: a link choice must be a current duplicate candidate unless picked on purpose.
func TestLinkChoiceMustBeCurrentCandidate(t *testing.T) {
	e := newEnv(t)
	other, err := profiles.CreatePerson(e.db, e.admin, profiles.PersonInput{FirstName: "Unrelated", LastName: "Someone"}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatal(err)
	}
	c := e.card(e.admin)
	d := e.acceptAll(e.admin, c)
	d.Company = captures.EntityChoice{Action: "skip"}
	d.Person = captures.EntityChoice{Action: "link", ID: other.ID.String()}
	if _, err := e.svc.Confirm(e.db, e.admin, c.ID, d); !errors.Is(err, captures.ErrConflict) {
		t.Fatalf("a stale link must be refused, got %v", err)
	}
	d.Person.Pick = true
	if _, err := e.svc.Confirm(e.db, e.admin, c.ID, d); err != nil {
		t.Fatalf("an explicit pick is allowed: %v", err)
	}
}

// H7/M10: ids and files derived from a client key never collide across users or tenants.
func TestSameClientKeyDifferentUsersAndTenantsNeverCollide(t *testing.T) {
	e := newEnv(t)
	k := key()
	in := captures.CreateInput{Method: captures.MethodCard, ClientKey: k, Data: jpegBytes, DeclaredMIME: "image/jpeg"}
	seen := map[string]bool{}
	for _, a := range []profiles.Actor{e.sales, e.admin, e.other} {
		c, err := e.svc.Submit(e.db, a, in)
		if err != nil {
			t.Fatal(err)
		}
		if c.CreatedBy != a.UserID || c.TenantID != a.TenantID {
			t.Fatalf("capture belongs to someone else: %+v", c)
		}
		key := c.ID.String() + c.MediaKey
		if seen[c.ID.String()] || seen[c.MediaKey] {
			t.Fatal("id or file collided")
		}
		seen[c.ID.String()], seen[c.MediaKey] = true, true
		_ = key
	}
	if e.store.Count() != 3 {
		t.Errorf("three separate files expected, got %d", e.store.Count())
	}
}

// M3: lead signals and capture references follow a merge, and come back on undo.
func TestMergeMovesSignalsAndCaptureRefsAndUndoRestores(t *testing.T) {
	e := newEnv(t)
	form := func(first, last string) *captures.ConfirmResult {
		r, err := e.svc.SubmitForm(e.db, e.admin, captures.FormInput{ClientKey: key(), Values: map[string]string{"person_first_name": first, "person_last_name": last, "need": "pumps"}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := form("Alpha", "Surname"), form("Zed", "Othername")
	merge, err := profiles.MergePeople(e.db, e.admin, *a.PersonID, *b.PersonID)
	if err != nil {
		t.Fatal(err)
	}
	if n := e.count(&models.LeadSignal{}, "contact_id = ?", *b.PersonID); n != 0 {
		t.Errorf("%d signals still point at the merged person", n)
	}
	if n := e.count(&models.Capture{}, "contact_id = ?", *b.PersonID); n != 0 {
		t.Errorf("%d captures still point at the merged person", n)
	}
	if n := e.count(&models.LeadSignal{}, "contact_id = ?", *a.PersonID); n < 2 {
		t.Errorf("survivor should hold both persons' signals, has %d", n)
	}
	id, _ := uuid.Parse(merge.ID)
	if _, err := profiles.UndoMerge(e.db, e.admin, id); err != nil {
		t.Fatal(err)
	}
	if n := e.count(&models.Capture{}, "contact_id = ?", *b.PersonID); n != 1 {
		t.Errorf("undo must give the capture back, got %d", n)
	}
}

// M9: a flagged value is never saved, even as a suggestion, unless the reviewer acts on it.
func TestUntouchedProtectedValueIsNeverStored(t *testing.T) {
	e := newEnv(t)
	e.ai.Text = func(string) (string, error) {
		return `{"fields":[
		 {"key":"person_first_name","value":"Chipo","confidence":0.9},{"key":"person_last_name","value":"Banda","confidence":0.9},
		 {"key":"need","value":"Is a devout Muslim and needs prayer rooms","confidence":0.95}]}`, nil
	}
	c := e.note(e.admin, "met Chipo")
	v := e.svc.View(e.db, e.admin, c, nil, nil)
	d := captures.Draft{Person: captures.EntityChoice{Action: "create"}, Company: captures.EntityChoice{Action: "skip"}}
	for _, f := range v.Fields {
		if f.Key == "person_first_name" || f.Key == "person_last_name" {
			d.Fields = append(d.Fields, captures.DraftField{ID: f.ID, Action: "accept"})
		}
		if f.Key == "need" && !f.Protected {
			t.Fatal("the need must be flagged")
		}
	}
	if _, err := e.svc.Confirm(e.db, e.admin, c.ID, d); err != nil {
		t.Fatal(err)
	}
	if n := e.count(&models.ProfileFieldValue{}, "field = 'stated_needs'"); n != 0 {
		t.Errorf("a flagged value was stored without a decision (%d rows)", n)
	}
}

// N1: a failing database query must never turn into "nothing refers to these files".
func TestOrphanSweepDeletesNothingWhenTheDatabaseFails(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.card(e.sales)
	old := e.now.Add(-72 * time.Hour)
	for _, k := range []string{"captures/tenant-a/a.jpg", "captures/tenant-a/b.jpg"} {
		e.store.Put(ctx, k, "image/jpeg", jpegBytes)
		e.store.Modified[k] = old
	}
	e.store.Modified[e.reload(c).MediaKey] = old // the real capture's file is old too
	sqlDB, _ := e.db.DB()
	sqlDB.Close() // every query now fails
	if n := e.svc.PurgeOrphanBlobs(e.db); n != 0 {
		t.Errorf("removed %d files although the database could not be read", n)
	}
	if e.store.Count() != 3 {
		t.Errorf("files left: %d, want all 3", e.store.Count())
	}
}

// N1: a sweep that would remove most of the store is refused.
func TestOrphanSweepRefusesMassDeletion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := e.now.Add(-72 * time.Hour)
	for i := 0; i < 60; i++ {
		k := fmt.Sprintf("captures/tenant-a/orphan-%d.jpg", i)
		e.store.Put(ctx, k, "image/jpeg", jpegBytes)
		e.store.Modified[k] = old
	}
	if n := e.svc.PurgeOrphanBlobs(e.db); n != 0 || e.store.Count() != 60 {
		t.Errorf("a sweep with no referenced files at all must stop: removed %d, left %d", n, e.store.Count())
	}
}

// N8: a match offered because the person works at the matched company must be accepted at confirm.
func TestLinkOfferedBecauseOfSameCompanyIsAccepted(t *testing.T) {
	e := newEnv(t)
	co, err := profiles.CreateCompany(e.db, e.admin, profiles.CompanyInput{Name: "Acme Ltd", Website: "https://acme.example"}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := profiles.CreatePerson(e.db, e.admin, profiles.PersonInput{FirstName: "Chipo Mary Ann", LastName: "Banda", CompanyID: &co.ID}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatal(err)
	}
	in := captures.FormInput{ClientKey: key(), Values: map[string]string{
		"person_first_name": "Chipo Mary", "person_last_name": "Banda", "company_name": "Acme Limited", "company_website": "acme.example"},
		Person: captures.EntityChoice{Action: "link", ID: p.ID.String()}}
	res, err := e.svc.SubmitForm(e.db, e.admin, in)
	if err != nil {
		t.Fatalf("the offered match must be accepted: %v", err)
	}
	if res.PersonID == nil || *res.PersonID != p.ID {
		t.Errorf("linked to %v, want %v", res.PersonID, p.ID)
	}
}

// N16: a typed transcript must not replace one the AI already produced.
func TestTypedTranscriptDoesNotOverwriteAnAITranscript(t *testing.T) {
	e := newEnv(t)
	e.ai.Text = func(string) (string, error) { return "", errors.New("extraction down") }
	c := e.voice(e.sales)
	if c.Status != captures.StatusAIFailed || e.reload(c).RawText == "" {
		t.Fatalf("setup: want an AI transcript and a failed extraction, got %s", c.Status)
	}
	before := e.reload(c).RawText
	if _, err := e.svc.SetTranscript(e.db, e.sales, c.ID, "something I typed instead"); err == nil {
		t.Error("a typed transcript over an AI transcript must be refused")
	}
	if e.reload(c).RawText != before {
		t.Error("the AI transcript was overwritten")
	}
}
