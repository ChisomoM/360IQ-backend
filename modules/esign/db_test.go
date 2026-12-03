package esign_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/contracts"
	"backend/modules/esign"
	"backend/modules/profiles"
	config "backend/pkg"
	"backend/services"

	"github.com/go-pdf/fpdf"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenant = "tenant-a"

type memFiles struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (f *memFiles) Read(_ string, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.m[path]
	if !ok {
		return nil, errors.New("missing")
	}
	return append([]byte(nil), b...), nil
}

func (f *memFiles) Write(_ string, path string, data []byte, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[path] = append([]byte(nil), data...)
	return nil
}

type mailbox struct {
	mu   sync.Mutex
	all  []esign.Mail
	fail map[string]bool
}

func (m *mailbox) Send(x esign.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail[x.To] {
		return errors.New("550 mailbox unavailable")
	}
	m.all = append(m.all, x)
	return nil
}

func (m *mailbox) to(addr string) []esign.Mail {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []esign.Mail
	for _, x := range m.all {
		if x.To == addr {
			out = append(out, x)
		}
	}
	return out
}

var linkRe = regexp.MustCompile(`/sign#([A-Za-z0-9_-]{40,64})`)
var codeRe = regexp.MustCompile(`monospace">(\d{6})<`)

// lastLink is the token in the latest email to addr that carries a link.
func (m *mailbox) lastLink(t *testing.T, addr string) string {
	t.Helper()
	ms := m.to(addr)
	for i := len(ms) - 1; i >= 0; i-- {
		if g := linkRe.FindStringSubmatch(ms[i].HTML); g != nil {
			return g[1]
		}
	}
	t.Fatalf("no link emailed to %s", addr)
	return ""
}

func (m *mailbox) lastCode(t *testing.T, addr string) string {
	t.Helper()
	ms := m.to(addr)
	for i := len(ms) - 1; i >= 0; i-- {
		if g := codeRe.FindStringSubmatch(ms[i].HTML); g != nil {
			return g[1]
		}
	}
	t.Fatalf("no code emailed to %s", addr)
	return ""
}

type env struct {
	t      *testing.T
	db     *gorm.DB
	svc    *esign.Service
	files  *memFiles
	mail   *mailbox
	now    time.Time
	sender esign.Sender
	user   models.User
	cs     *contracts.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tdb := testdb.New(t)
	if err := tdb.AutoMigrate(&models.DocumentVersion{}, &models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	if err := profiles.Migrate(tdb, nil); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := esign.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	tn := models.Tenant{Name: tenant, Config: "{}", Features: "{}"}
	if err := tdb.Create(&tn).Error; err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: tdb, files: &memFiles{m: map[string][]byte{}}, mail: &mailbox{fail: map[string]bool{}}, now: time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)}
	e.user = testdb.User(t, tdb, tenant, "admin")
	e.sender = esign.Sender{UserID: e.user.ID, TenantID: tenant, User: &e.user, IP: "10.0.0.1", Device: "test"}
	e.cs = contracts.NewService(nil, nil, nil, "https://app.example.test")
	e.cs.Now = func() time.Time { return e.now }
	keys := esign.NewKeys("jwt-secret-for-tests", "k1", "seal-key-for-tests-0123456789", "")
	e.svc = esign.NewService(tdb, e.files, e.mail, esign.DocumentVersions{Docs: services.NewDocumentService()}, e.cs, keys, "https://app.example.test")
	e.svc.Now = func() time.Time { return e.now }
	e.svc.Background = func(f func()) { f() }
	return e
}

func pdfBytes(t *testing.T, pages int, label string) []byte {
	t.Helper()
	p := fpdf.New("P", "pt", "A4", "")
	p.SetFont("Helvetica", "", 12)
	for i := 0; i < pages; i++ {
		p.AddPage()
		p.Cell(200, 20, fmt.Sprintf("%s page %d", label, i+1))
	}
	var b bytes.Buffer
	if err := p.Output(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (e *env) doc(name string, data []byte) models.Document {
	e.t.Helper()
	path := "documents/" + uuid.NewString() + name[strings.LastIndex(name, "."):]
	e.files.m[path] = data
	d := models.Document{Title: "Services agreement", FileName: name, FilePath: path, DocumentType: "contract", FileType: strings.TrimPrefix(name[strings.LastIndex(name, "."):], "."),
		OwnerID: e.user.ID, CreatedByID: e.user.ID, VisibilityLevel: "public", Version: 1, Status: "active", FileHash: esign.SHA256Hex(data)}
	d.TenantID = tenant
	if err := e.db.Create(&d).Error; err != nil {
		e.t.Fatal(err)
	}
	return d
}

func sigPNG(t *testing.T) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 200, 60))
	for x := 10; x < 190; x++ {
		img.Set(x, 30+x%7, color.NRGBA{10, 10, 60, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func ptr[T any](v T) *T { return &v }

type person struct {
	key, name, email, role string
	order                  int
}

func (e *env) input(doc models.Document, order, verify string, people ...person) esign.EnvelopeInput {
	in := esign.EnvelopeInput{DocumentID: doc.ID, Title: "Services agreement", Message: "Please sign by Friday.", SigningOrder: order, VerifyMethod: verify}
	for _, p := range people {
		in.Recipients = append(in.Recipients, esign.RecipientInput{Key: p.key, Name: p.name, Email: p.email, Role: p.role, Order: p.order, AccessCode: "ORANGE-42"})
		if p.role == esign.RoleSigner {
			in.Fields = append(in.Fields,
				esign.FieldInput{RecipientKey: p.key, Type: esign.FieldSignature, Page: 2, X: 0.1, Y: 0.8, W: 0.3, H: 0.06},
				esign.FieldInput{RecipientKey: p.key, Type: esign.FieldDate, Page: 2, X: 0.5, Y: 0.8, W: 0.2, H: 0.03},
				esign.FieldInput{RecipientKey: p.key, Type: esign.FieldName, Page: 2, X: 0.5, Y: 0.85, W: 0.3, H: 0.03})
		}
	}
	return in
}

func (e *env) send(in esign.EnvelopeInput) *models.ESignEnvelope {
	e.t.Helper()
	env, err := e.svc.CreateDraft(e.db, e.sender, in)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.svc.Send(e.db, e.sender, env.ID); err != nil {
		e.t.Fatal(err)
	}
	return env
}

var cl = esign.Client{IP: "41.1.2.3", Device: "Mozilla/5.0 (iPhone)"}

// signIn verifies with the emailed code and returns the token and session.
func (e *env) signIn(addr string) (string, string) {
	e.t.Helper()
	tok := e.mail.lastLink(e.t, addr)
	if _, err := e.svc.OpenLink(e.db, tok, cl); err != nil {
		e.t.Fatal(err)
	}
	if err := e.svc.SendCode(e.db, tok, cl); err != nil {
		e.t.Fatal(err)
	}
	sess, err := e.svc.Verify(e.db, tok, e.mail.lastCode(e.t, addr), cl)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok, sess
}

func (e *env) sign(tok, sess string) string {
	e.t.Helper()
	st, err := e.svc.Sign(e.db, tok, sess, esign.SignInput{Consent: true, ConsentVersion: esign.ConsentVersion, PrivacyVersion: esign.PrivacyVersion,
		SignatureMethod: "DRAW", Signature: sigPNG(e.t)}, cl)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) detail(id uuid.UUID) *esign.EnvelopeView {
	e.t.Helper()
	v, err := e.svc.Detail(e.db, e.sender, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func recipient(v *esign.EnvelopeView, email string) esign.RecipientView {
	for _, r := range v.Recipients {
		if r.Email == email {
			return r
		}
	}
	return esign.RecipientView{}
}

func TestParallelSigningCompletesSealsAndVersions(t *testing.T) {
	e := newEnv(t)
	orig := pdfBytes(t, 2, "Agreement")
	doc := e.doc("agreement.pdf", orig)
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyEmailCode,
		person{"a", "Ann Banda", "ann@client.example", esign.RoleSigner, 1},
		person{"b", "Ben Phiri", "ben@client.example", esign.RoleSigner, 1},
		person{"c", "Chola Mwale", "chola@client.example", esign.RoleCC, 1}))

	if len(e.mail.to("chola@client.example")) != 0 {
		t.Fatal("a CC gets nothing before completion")
	}
	tokA := e.mail.lastLink(t, "ann@client.example")
	_ = e.mail.lastLink(t, "ben@client.example") // both are emailed at once
	inv := e.mail.to("ann@client.example")[0]
	if !strings.Contains(inv.HTML, "Please sign by Friday.") || !strings.Contains(inv.HTML, "Test Admin") || !strings.Contains(inv.HTML, "Services agreement") {
		t.Error("the invitation shows the sender, title and message")
	}

	// a mail scanner opening the link changes nothing and sends no code
	st, err := e.svc.OpenLink(e.db, tokA, cl)
	if err != nil || st.State != "VERIFY" || st.CodeSent {
		t.Fatalf("open: %+v %v", st, err)
	}
	if r := recipient(e.detail(env.ID), "ann@client.example"); r.Status != esign.RSent || r.ViewedAt != nil {
		t.Fatalf("opening the link does not mark Viewed: %+v", r)
	}
	if len(e.mail.to("ann@client.example")) != 1 {
		t.Fatal("no code is sent on open")
	}
	if _, err := e.svc.View(e.db, tokA, "made-up"); !errors.Is(err, esign.ErrSession) {
		t.Fatal("the document needs verification")
	}

	tokA, sessA := e.signIn("ann@client.example")
	v := e.detail(env.ID)
	if r := recipient(v, "ann@client.example"); r.Status != esign.RViewed || v.Status != esign.StatusViewed {
		t.Fatalf("verified = viewed: %s %s", r.Status, v.Status)
	}
	view, err := e.svc.View(e.db, tokA, sessA)
	if err != nil || len(view.Fields) != 3 || !view.CanAct || view.ConsentText == "" {
		t.Fatalf("view: %+v %v", view, err)
	}
	pdf, err := e.svc.Document(e.db, tokA, sessA, cl)
	if err != nil || !bytes.Equal(pdf, orig) {
		t.Fatal("the signer sees exactly the bytes that were sent")
	}
	if st := e.sign(tokA, sessA); st != esign.StatusPartiallySigned {
		t.Fatalf("after one of two: %s", st)
	}
	if _, _, err := e.svc.Copy(e.db, tokA, sessA, cl); err != nil {
		t.Fatalf("the signer can download their copy: %v", err)
	}
	if n := len(e.mail.to(e.user.Email)); n == 0 {
		t.Error("the sender is emailed when someone signs")
	}

	tokB, sessB := e.signIn("ben@client.example")
	if st := e.sign(tokB, sessB); st != esign.StatusCompleted {
		t.Fatalf("after both: %s", st)
	}
	v = e.detail(env.ID)
	if v.FinalHash == "" || v.FinalHash == v.OriginalHash || v.FinalVersion != 2 || v.Seal == "" || v.SealKeyID != "k1" {
		t.Fatalf("sealed: %+v", v.ESignEnvelope)
	}
	if !v.ChainVerified {
		t.Fatal("the audit trail chain verifies")
	}
	var d models.Document
	e.db.First(&d, "id = ?", doc.ID)
	if d.Version != 2 || d.FileHash != v.FinalHash || d.Status != "signed" {
		t.Fatalf("the sealed copy is the current version: %+v", d)
	}
	var ver models.DocumentVersion
	if err := e.db.Where("document_id = ? AND version_number = 2", doc.ID).First(&ver).Error; err != nil || ver.FileHash != v.FinalHash {
		t.Fatal("stored with the existing versioning, with its hash")
	}
	sealed := e.files.m[ver.FilePath]
	if esign.SHA256Hex(sealed) != v.FinalHash {
		t.Fatal("the stored file matches the recorded hash")
	}
	if n, _ := esign.PageCount(sealed); n < 3 {
		t.Fatalf("the certificate pages are appended: %d pages", n)
	}
	for _, addr := range []string{"ann@client.example", "ben@client.example", "chola@client.example"} {
		ms := e.mail.to(addr)
		last := ms[len(ms)-1]
		if !strings.HasPrefix(last.Subject, "Completed") || len(last.Attachments) != 1 || esign.SHA256Hex(last.Attachments[0].Data) != v.FinalHash {
			t.Errorf("%s gets the sealed copy: %q", addr, last.Subject)
		}
	}
	if r := recipient(v, "chola@client.example"); r.Status != esign.RCopied {
		t.Errorf("CC status %s", r.Status)
	}
	// every event the brief lists is in the trail, with IP, device, method and hash
	seen := map[string]bool{}
	for _, ev := range v.Events {
		seen[ev.Event] = true
		if ev.Event == esign.EvSigned {
			if ev.IP != cl.IP || ev.Device != cl.Device || ev.VerifyMethod != esign.VerifyEmailCode || ev.DocumentHash != v.OriginalHash {
				t.Errorf("signed event: %+v", ev)
			}
			if !strings.Contains(ev.Details, esign.ConsentVersion) || !strings.Contains(ev.Details, "privacy_sha256") {
				t.Errorf("what was agreed is recorded: %s", ev.Details)
			}
		}
	}
	for _, want := range []string{esign.EvSent, esign.EvOpened, esign.EvCodeSent, esign.EvVerified, esign.EvViewed, esign.EvSigned, esign.EvAllActed, esign.EvCompleted, esign.EvCopyEmailed} {
		if !seen[want] {
			t.Errorf("missing event %s", want)
		}
	}
	// the audit export is downloadable and says what was agreed
	b, err := e.svc.ExportAudit(e.db, e.sender, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ex esign.AuditExport
	if err := json.Unmarshal(b, &ex); err != nil || !ex.ChainVerified || len(ex.Agreed) != 2 || ex.FinalHash != v.FinalHash {
		t.Fatalf("export: %+v %v", ex, err)
	}
	if _, err := e.svc.AuditPDF(e.db, e.sender, env.ID); err != nil {
		t.Fatal(err)
	}
	// the public check knows the sealed file, and nothing else
	chk, err := e.svc.CheckSeal(e.db, v.FinalHash)
	if err != nil || !chk.Sealed || !chk.SealValid || chk.Reference != env.ID.String() {
		t.Fatalf("check: %+v %v", chk, err)
	}
	if chk, _ := e.svc.CheckSeal(e.db, v.OriginalHash); chk.Sealed {
		t.Fatal("the unsigned original is not a sealed file")
	}
	// completion runs once: running it again changes nothing
	if err := e.svc.Complete(e.db, tenant, env.ID); err != nil {
		t.Fatal(err)
	}
	var versions int64
	e.db.Model(&models.DocumentVersion{}).Where("document_id = ?", doc.ID).Count(&versions)
	if versions != 1 {
		t.Fatalf("one sealed version, got %d", versions)
	}
}

func TestSequentialOrderViewerAndApprover(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderSequential, esign.VerifyLink,
		person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1},
		person{"v", "Vera", "vera@x.example", esign.RoleViewer, 2},
		person{"p", "Paul", "paul@x.example", esign.RoleApprover, 2},
		person{"b", "Ben", "ben@x.example", esign.RoleSigner, 3}))
	if len(e.mail.to("paul@x.example")) != 0 || len(e.mail.to("ben@x.example")) != 0 {
		t.Fatal("later steps wait")
	}
	if len(e.mail.to("vera@x.example")) != 1 {
		t.Fatal("a viewer gets their link at send and never holds up the queue")
	}
	// link only: verification is the explicit tap
	tok := e.mail.lastLink(t, "ann@x.example")
	if _, err := e.svc.OpenLink(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	if r := recipient(e.detail(env.ID), "ann@x.example"); r.Status != esign.RSent {
		t.Fatal("not viewed before the tap")
	}
	sess, err := e.svc.Verify(e.db, tok, "", cl)
	if err != nil {
		t.Fatal(err)
	}
	e.sign(tok, sess)
	if len(e.mail.to("paul@x.example")) != 1 || len(e.mail.to("ben@x.example")) != 0 {
		t.Fatal("only the next step is notified")
	}
	ptok := e.mail.lastLink(t, "paul@x.example")
	psess, _ := e.svc.Verify(e.db, ptok, "", cl)
	if _, err := e.svc.Sign(e.db, ptok, psess, esign.SignInput{Consent: true, ConsentVersion: esign.ConsentVersion, PrivacyVersion: esign.PrivacyVersion, SignatureMethod: "DRAW", Signature: sigPNG(t)}, cl); err == nil {
		t.Fatal("an approver cannot sign")
	}
	if _, err := e.svc.Approve(e.db, ptok, psess, true, esign.ConsentVersion, esign.PrivacyVersion, cl); err != nil {
		t.Fatal(err)
	}
	btok := e.mail.lastLink(t, "ben@x.example")
	bsess, _ := e.svc.Verify(e.db, btok, "", cl)
	if st := e.sign(btok, bsess); st != esign.StatusCompleted {
		t.Fatalf("completed without the viewer: %s", st)
	}
}

func TestCodeExpiresAndLocksOut(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyEmailCode, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	tok := e.mail.lastLink(t, "ann@x.example")
	if err := e.svc.SendCode(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	code := e.mail.lastCode(t, "ann@x.example")
	if err := e.svc.SendCode(e.db, tok, cl); !errors.Is(err, esign.ErrTooMany) {
		t.Fatal("codes cannot be sent back to back")
	}
	e.now = e.now.Add(11 * time.Minute)
	if _, err := e.svc.Verify(e.db, tok, code, cl); !errors.Is(err, esign.ErrInvalid) {
		t.Fatal("a code expires")
	}
	if err := e.svc.SendCode(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	code = e.mail.lastCode(t, "ann@x.example")
	var last error
	for i := 0; i < e.svc.LockAfter; i++ {
		if i%e.svc.CodeTries == 0 && i > 0 {
			e.now = e.now.Add(time.Minute)
			if err := e.svc.SendCode(e.db, tok, cl); err != nil {
				t.Fatal(err)
			}
		}
		_, last = e.svc.Verify(e.db, tok, "000000", cl)
	}
	if !errors.Is(last, esign.ErrLocked) {
		t.Fatalf("locked after repeated failures: %v", last)
	}
	if _, err := e.svc.Verify(e.db, tok, e.mail.lastCode(t, "ann@x.example"), cl); !errors.Is(err, esign.ErrLocked) {
		t.Fatal("even the right code is refused while locked")
	}
	if st, _ := e.svc.OpenLink(e.db, tok, cl); st.State != "LOCKED" {
		t.Fatal("the page says it is locked")
	}
	e.now = e.now.Add(31 * time.Minute)
	if err := e.svc.SendCode(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Verify(e.db, tok, e.mail.lastCode(t, "ann@x.example"), cl); err != nil {
		t.Fatalf("the lock ends: %v", err)
	}
	seen := map[string]bool{}
	for _, ev := range e.detail(env.ID).Events {
		seen[ev.Event] = true
	}
	if !seen[esign.EvLocked] || !seen[esign.EvCodeFailed] {
		t.Error("failures and the lockout are audited")
	}
}

func TestDeclineAndRejectStopTheEnvelope(t *testing.T) {
	for _, role := range []string{esign.RoleSigner, esign.RoleApprover} {
		e := newEnv(t)
		doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
		env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink,
			person{"a", "Ann", "ann@x.example", role, 1}, person{"b", "Ben", "ben@x.example", esign.RoleSigner, 1}))
		tok := e.mail.lastLink(t, "ann@x.example")
		sess, _ := e.svc.Verify(e.db, tok, "", cl)
		if err := e.svc.Decline(e.db, tok, sess, "", cl); err == nil {
			t.Fatal("a reason is required")
		}
		if err := e.svc.Decline(e.db, tok, sess, "The fee is wrong", cl); err != nil {
			t.Fatal(err)
		}
		v := e.detail(env.ID)
		if v.Status != esign.StatusDeclined || recipient(v, "ann@x.example").DeclineReason != "The fee is wrong" {
			t.Fatalf("declined: %s", v.Status)
		}
		ben := e.mail.to("ben@x.example")
		if !strings.Contains(ben[len(ben)-1].Subject, "withdrawn") {
			t.Error("the others are told it was withdrawn")
		}
		sm := e.mail.to(e.user.Email)
		if len(sm) == 0 || !strings.Contains(sm[len(sm)-1].HTML, "The fee is wrong") {
			t.Error("the sender is emailed with the reason")
		}
		items, _, _ := e.svc.Notifications(e.db, e.sender, true)
		if len(items) == 0 {
			t.Error("and notified in the app")
		}
		if st, _ := e.svc.OpenLink(e.db, e.mail.lastLink(t, "ben@x.example"), cl); st.State != "CLOSED" {
			t.Error("other links close")
		}
	}
}

func TestResendReplaceCancel(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	v := e.detail(env.ID)
	rid := v.Recipients[0].ID
	old := e.mail.lastLink(t, "ann@x.example")
	if err := e.svc.Resend(e.db, e.sender, env.ID, rid); err != nil {
		t.Fatal(err)
	}
	fresh := e.mail.lastLink(t, "ann@x.example")
	if fresh == old {
		t.Fatal("a new link")
	}
	if _, err := e.svc.OpenLink(e.db, old, cl); !errors.Is(err, esign.ErrLink) {
		t.Fatal("the old link stops working")
	}
	if err := e.svc.Replace(e.db, e.sender, env.ID, rid, "ann.banda@new.example", "Ann Banda"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenLink(e.db, fresh, cl); !errors.Is(err, esign.ErrLink) {
		t.Fatal("the link to the old address stops working")
	}
	tok := e.mail.lastLink(t, "ann.banda@new.example")
	if _, err := e.svc.OpenLink(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.Remind(e.db, e.sender, env.ID, nil); err != nil || n != 1 {
		t.Fatalf("remind: %d %v", n, err)
	}
	if e.mail.lastLink(t, "ann.banda@new.example") != tok {
		t.Fatal("a reminder carries the same link")
	}
	if err := e.svc.Cancel(e.db, e.sender, env.ID, "Wrong draft"); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.OpenLink(e.db, tok, cl); st.State != "CLOSED" || st.ClosedReason != esign.StatusCancelled {
		t.Fatal("a cancelled request's link shows it is closed")
	}
	if _, err := e.svc.Verify(e.db, tok, "", cl); err == nil {
		t.Fatal("and opens nothing")
	}
	seen := map[string]bool{}
	for _, ev := range e.detail(env.ID).Events {
		seen[ev.Event] = true
	}
	for _, want := range []string{esign.EvResent, esign.EvEmailReplaced, esign.EvReminded, esign.EvCancelled} {
		if !seen[want] {
			t.Errorf("missing %s", want)
		}
	}
}

func TestSweepRemindsWarnsAndExpires(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	in := e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1})
	in.ExpiryDays, in.WarnDays, in.RemindEvery = 7, ptr(2), ptr(2)
	env := e.send(in)
	e.now = e.now.Add(49 * time.Hour)
	if r := e.svc.Sweep(e.db); r.Reminded != 1 {
		t.Fatalf("automatic reminder: %+v", r)
	}
	e.now = e.now.Add(3 * 24 * time.Hour) // 5 days 1 hour: inside the 2-day warning
	if r := e.svc.Sweep(e.db); r.Warned != 1 {
		t.Fatalf("expiry warning: %+v", r)
	}
	if ms := e.mail.to("ann@x.example"); !strings.HasPrefix(ms[len(ms)-1].Subject, "Expires soon") {
		t.Error("the signer is warned")
	}
	e.now = e.now.Add(2 * 24 * time.Hour)
	if r := e.svc.Sweep(e.db); r.Expired != 1 {
		t.Fatalf("expiry: %+v", r)
	}
	if v := e.detail(env.ID); v.Status != esign.StatusExpired {
		t.Fatalf("status %s", v.Status)
	}
	if st, _ := e.svc.OpenLink(e.db, e.mail.lastLink(t, "ann@x.example"), cl); st.State != "CLOSED" {
		t.Error("an expired link opens nothing")
	}
}

func TestPinnedVersionAndRestart(t *testing.T) {
	e := newEnv(t)
	orig := pdfBytes(t, 2, "Original")
	doc := e.doc("agreement.pdf", orig)
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	// someone uploads a new version while the envelope is out
	newer := pdfBytes(t, 2, "Changed")
	e.files.m["documents/v2.pdf"] = newer
	v2 := models.DocumentVersion{FilePath: "documents/v2.pdf", FileName: "agreement.pdf", FileHash: esign.SHA256Hex(newer), UploadedByID: e.user.ID}
	v2.TenantID = tenant
	if err := services.NewDocumentService().CreateVersion(e.db, doc.ID, &v2); err != nil {
		t.Fatal(err)
	}
	if !e.detail(env.ID).DocumentChanged {
		t.Fatal("the sender sees the document changed")
	}
	tok := e.mail.lastLink(t, "ann@x.example")
	sess, _ := e.svc.Verify(e.db, tok, "", cl)
	got, err := e.svc.Document(e.db, tok, sess, cl)
	if err != nil || !bytes.Equal(got, orig) {
		t.Fatal("the signer still sees the pinned version")
	}
	// cancel and resend: a new draft with the same people and fields
	draft, err := e.svc.Restart(e.db, e.sender, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.detail(env.ID).Status != esign.StatusCancelled {
		t.Fatal("the old request is cancelled")
	}
	dv := e.detail(draft.ID)
	if dv.Status != esign.StatusDraft || len(dv.Recipients) != 1 || len(dv.Fields) != 3 {
		t.Fatalf("draft: %+v", dv.Status)
	}
	if err := e.svc.Send(e.db, e.sender, draft.ID); err != nil {
		t.Fatal(err)
	}
	if e.detail(draft.ID).OriginalHash != esign.SHA256Hex(newer) || e.detail(draft.ID).OriginalVersion != 2 {
		t.Fatal("the new request pins the new version")
	}
}

func TestContractShowsSignedAndConfirmedTerm(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	acc := models.Account{Name: "Mukuba Copper Ltd"}
	acc.TenantID = tenant
	e.db.Create(&acc)
	contact := models.Contact{FirstName: "Ann", LastName: "Banda", Email: "ann@mukuba.example", TenantID: tenant}
	e.db.Create(&contact)
	c := models.Contract{DocumentID: doc.ID, AccountID: acc.ID, Title: "Services agreement", CreatedBy: e.user.ID, Stage: contracts.StageDone, DocumentVersion: 1}
	c.TenantID = tenant
	e.db.Create(&c)
	cs := models.ContractSigner{ContractID: c.ID, ContactID: contact.ID}
	cs.TenantID = tenant
	e.db.Create(&cs)

	pre, err := e.svc.ContractSigners(e.db, e.sender, c.ID, false)
	if err != nil || len(pre) != 1 || pre[0].Email != "ann@mukuba.example" || pre[0].ContractSignerID == nil {
		t.Fatalf("prefill from the contract signers: %+v %v", pre, err)
	}
	in := e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "", "", esign.RoleSigner, 1})
	in.ContractID = &c.ID
	in.Recipients[0].ContactID, in.Recipients[0].ContractSignerID = pre[0].ContactID, pre[0].ContractSignerID
	env := e.send(in)
	if env.ContractID == nil {
		t.Fatal("the envelope knows its contract")
	}
	tok := e.mail.lastLink(t, "ann@mukuba.example")
	sess, _ := e.svc.Verify(e.db, tok, "", cl)
	e.sign(tok, sess)

	actor := profiles.Actor{UserID: e.user.ID, TenantID: tenant, User: &e.user, CanSeeSensitive: true}
	view, err := e.cs.Detail(e.db, actor, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.SignedDate == nil || *view.SignedDate != "2026-06-01" || view.NewerVersion {
		t.Fatalf("contract: signed %v newer %v", view.SignedDate, view.NewerVersion)
	}
	var term models.ContractTerm
	if err := e.db.Where("contract_id = ? AND key = ?", c.ID, contracts.TermSignedDate).First(&term).Error; err != nil || term.Review != contracts.ReviewConfirmed {
		t.Fatalf("the signing date is a confirmed term: %+v %v", term, err)
	}
	var sig models.LeadSignal
	if err := e.db.Where("contract_id = ? AND field = ?", c.ID, contracts.TermSignedDate).First(&sig).Error; err != nil || sig.Value != "2026-06-01" {
		t.Fatalf("and goes out through the signal path: %v", err)
	}
	var r models.ESignRecipient
	e.db.Where("envelope_id = ?", env.ID).First(&r)
	if r.ContractSignerID == nil || *r.ContractSignerID != cs.ID {
		t.Fatal("the recipient is linked to the contract signer")
	}
}

func TestLastTwoSignersAtOnceCompleteOnce(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink,
		person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}, person{"b", "Ben", "ben@x.example", esign.RoleSigner, 1}))
	type ts struct{ tok, sess string }
	var both []ts
	for _, a := range []string{"ann@x.example", "ben@x.example"} {
		tok := e.mail.lastLink(t, a)
		sess, err := e.svc.Verify(e.db, tok, "", cl)
		if err != nil {
			t.Fatal(err)
		}
		both = append(both, ts{tok, sess})
	}
	var wg sync.WaitGroup
	for _, x := range both {
		wg.Add(1)
		go func(x ts) {
			defer wg.Done()
			_, _ = e.svc.Sign(e.db, x.tok, x.sess, esign.SignInput{Consent: true, ConsentVersion: esign.ConsentVersion, PrivacyVersion: esign.PrivacyVersion, SignatureMethod: "TYPE", Signature: sigPNG(t)}, cl)
		}(x)
	}
	wg.Wait()
	v := e.detail(env.ID)
	n := map[string]int{}
	for _, ev := range v.Events {
		n[ev.Event]++
	}
	if v.Status != esign.StatusCompleted || n[esign.EvAllActed] != 1 || n[esign.EvCompleted] != 1 || n[esign.EvSigned] != 2 {
		t.Fatalf("status %s events %v", v.Status, n)
	}
	var versions int64
	e.db.Model(&models.DocumentVersion{}).Where("document_id = ?", doc.ID).Count(&versions)
	if versions != 1 {
		t.Fatalf("one version, got %d", versions)
	}
}

func TestEmailFailureShowsAndResendWorks(t *testing.T) {
	e := newEnv(t)
	e.mail.fail["typo@x.exmaple"] = true
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "typo@x.exmaple", esign.RoleSigner, 1}))
	v := e.detail(env.ID)
	if v.Recipients[0].Status != esign.REmailFailed {
		t.Fatalf("status %s", v.Recipients[0].Status)
	}
	if err := e.svc.Replace(e.db, e.sender, env.ID, v.Recipients[0].ID, "ann@x.example", ""); err != nil {
		t.Fatal(err)
	}
	if r := e.detail(env.ID).Recipients[0]; r.Status != esign.RSent {
		t.Fatalf("after replacing: %s", r.Status)
	}
}

func TestPurgeKeepsTheChain(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	tok := e.mail.lastLink(t, "ann@x.example")
	sess, _ := e.svc.Verify(e.db, tok, "", cl)
	e.sign(tok, sess)
	e.now = e.now.Add(e.svc.KeepCompleted + time.Hour)
	if n := e.svc.Purge(e.db); n != 1 {
		t.Fatalf("purged %d", n)
	}
	v := e.detail(env.ID)
	if !v.ChainVerified {
		t.Fatal("the chain still verifies after the purge")
	}
	for _, ev := range v.Events {
		if strings.Contains(ev.ActorEmail+ev.Details+ev.IP, "ann@x.example") || strings.Contains(ev.IP, cl.IP) {
			t.Fatalf("personal data left: %+v", ev)
		}
	}
	if v.Recipients[0].Email != esign.PurgedMarker {
		t.Fatal("recipient data removed")
	}
	var d models.Document
	e.db.First(&d, "id = ?", doc.ID)
	if _, ok := e.files.m[d.FilePath]; !ok || d.FileHash != v.FinalHash {
		t.Fatal("the sealed PDF stays with the document")
	}
}

func TestSendRules(t *testing.T) {
	e := newEnv(t)
	word := e.doc("letter.docx", []byte("PK..."))
	_, err := e.svc.CreateDraft(e.db, e.sender, e.input(word, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	if err == nil || esign.UserMessage(err) != esign.NotPDF {
		t.Fatalf("non-PDF: %v", err)
	}
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	in := e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1})
	in.Fields = in.Fields[1:] // no signature field
	d, err := e.svc.CreateDraft(e.db, e.sender, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Send(e.db, e.sender, d.ID); err == nil || !strings.Contains(err.Error(), "signature field") {
		t.Fatalf("every signer needs a signature field: %v", err)
	}
	in = e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1})
	in.Fields[0].Page = 9
	d, _ = e.svc.CreateDraft(e.db, e.sender, in)
	if err := e.svc.Send(e.db, e.sender, d.ID); err == nil {
		t.Fatal("a field on a page that does not exist")
	}
	e.svc.Keys = esign.NewKeys("jwt", "", "", "")
	d, _ = e.svc.CreateDraft(e.db, e.sender, e.input(doc, esign.OrderParallel, esign.VerifyLink, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	if err := e.svc.Send(e.db, e.sender, d.ID); err == nil || !strings.Contains(err.Error(), "seal key") {
		t.Fatalf("no seal key, no sending: %v", err)
	}
}

func TestAccessCodeAndAppSession(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyAccessCode, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	tok := e.mail.lastLink(t, "ann@x.example")
	if _, err := e.svc.Verify(e.db, tok, "WRONG", cl); err == nil {
		t.Fatal("wrong access code")
	}
	if _, err := e.svc.Verify(e.db, tok, "orange-42", cl); err != nil {
		t.Fatalf("access code (case and spaces do not matter): %v", err)
	}

	// an internal user signs their own request from inside 360IQ
	colleague := testdb.User(t, e.db, tenant, "user")
	doc2 := e.doc("policy.pdf", pdfBytes(t, 2, "Policy"))
	in := e.input(doc2, esign.OrderParallel, esign.VerifyEmailCode, person{"a", "", "", esign.RoleSigner, 1})
	in.Recipients[0].UserID = &colleague.ID
	env2 := e.send(in)
	me := esign.Sender{UserID: colleague.ID, TenantID: tenant, User: &colleague}
	items, err := e.svc.Inbox(e.db, me)
	if err != nil || len(items) != 1 || items[0].EnvelopeID != env2.ID {
		t.Fatalf("inbox: %+v %v", items, err)
	}
	other := esign.Sender{UserID: e.user.ID, TenantID: tenant, User: &e.user}
	if _, _, err := e.svc.AppSession(e.db, other, env2.ID, items[0].RecipientID); err == nil {
		t.Fatal("only the recipient themself")
	}
	tok2, sess2, err := e.svc.AppSession(e.db, me, env2.ID, items[0].RecipientID)
	if err != nil {
		t.Fatal(err)
	}
	e.sign(tok2, sess2)
	for _, ev := range e.detail(env2.ID).Events {
		if ev.Event == esign.EvSigned && ev.VerifyMethod != esign.VerifyAppSession {
			t.Fatalf("verified by the 360IQ session: %s", ev.VerifyMethod)
		}
	}
	_ = env
}

// A signing email sent through the real email service without SMTP never puts
// the link token or the code in the log.
func TestSigningEmailsNeverLogTokenOrCode(t *testing.T) {
	e := newEnv(t)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	real := esign.EmailMailer{Email: services.NewEmailService(nilConfig())}
	e.svc.Mail = teeMailer{real, e.mail}
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	e.send(e.input(doc, esign.OrderParallel, esign.VerifyEmailCode, person{"a", "Ann", "ann@x.example", esign.RoleSigner, 1}))
	tok := e.mail.lastLink(t, "ann@x.example")
	if err := e.svc.SendCode(e.db, tok, cl); err != nil {
		t.Fatal(err)
	}
	code := e.mail.lastCode(t, "ann@x.example")
	out := buf.String()
	if !strings.Contains(out, "ann@x.example") {
		t.Fatalf("the emails went through the logging path: %q", out)
	}
	if strings.Contains(out, tok) || strings.Contains(out, code) {
		t.Fatal("a token or code reached the log")
	}
}

type teeMailer struct{ a, b esign.Mailer }

func (t teeMailer) Send(m esign.Mail) error {
	if err := t.a.Send(m); err != nil {
		return err
	}
	return t.b.Send(m)
}

func nilConfig() *config.Config { return &config.Config{} }

// Review point 5: a signer agrees to the exact consent and privacy text they
// were shown. A page opened before the text changed cannot sign with it, and
// nothing is recorded until they sign with the current versions.
func TestOutdatedConsentIsRefused(t *testing.T) {
	e := newEnv(t)
	doc := e.doc("agreement.pdf", pdfBytes(t, 2, "Agreement"))
	env := e.send(e.input(doc, esign.OrderParallel, esign.VerifyEmailCode,
		person{"a", "Ann Banda", "ann@client.example", esign.RoleSigner, 1}))
	tok, sess := e.signIn("ann@client.example")
	for _, in := range []esign.SignInput{
		{Consent: true, ConsentVersion: "consent-2020-01-01", PrivacyVersion: esign.PrivacyVersion, SignatureMethod: "DRAW", Signature: sigPNG(t)},
		{Consent: true, ConsentVersion: esign.ConsentVersion, PrivacyVersion: "privacy-2020-01-01", SignatureMethod: "DRAW", Signature: sigPNG(t)},
	} {
		if _, err := e.svc.Sign(e.db, tok, sess, in, cl); err == nil {
			t.Fatalf("signed with outdated terms %s / %s", in.ConsentVersion, in.PrivacyVersion)
		}
	}
	if r := recipient(e.detail(env.ID), "ann@client.example"); r.Status == esign.RSigned {
		t.Fatal("refused signatures must not count")
	}
	if st := e.sign(tok, sess); st == "" {
		t.Fatal("the current terms still sign")
	}
}
