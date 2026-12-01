package contracts_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/db"
	"backend/external/clients"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/contracts"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenant = "tenant-a"

const contractText = `SERVICES AGREEMENT between Mukuba Copper Ltd and Zamsolar Ltd.
1.1 This Agreement commences on 1 January 2026.
2.1 The Agreement runs for twelve (12) months and renews automatically for further periods of twelve months unless either party gives ninety (90) days written notice.
3.1 The Client shall pay ZMW 1,250,000.00 per year, within 30 days of invoice. Invoices go to accounts@mukuba.example.com.
9. This Agreement is governed by the laws of Zambia.`

const termsJSON = `{"terms":[
 {"key":"parties","value":"Mukuba Copper Ltd","quote":"between Mukuba Copper Ltd and Zamsolar Ltd","page":0,"clause":"","confidence":0.95},
 {"key":"start_date","value":"2026-01-01","quote":"This Agreement commences on 1 January 2026.","page":0,"clause":"1.1","confidence":0.95},
 {"key":"term_length","value":"12 months","quote":"The Agreement runs for twelve (12) months","page":0,"clause":"2.1","confidence":0.9},
 {"key":"renewal_type","value":"AUTO","quote":"renews automatically for further periods of twelve months","page":0,"clause":"2.1","confidence":0.9},
 {"key":"notice_period","value":"90 days","quote":"unless either party gives ninety (90) days written notice","page":0,"clause":"2.1","confidence":0.9},
 {"key":"contract_value","value":"ZMW 1250000","quote":"The Client shall pay ZMW 1,250,000.00 per year","page":0,"clause":"3.1","confidence":0.9},
 {"key":"payment_terms","value":"Within 30 days of invoice","quote":"within 30 days of invoice. Invoices go to accounts@mukuba.example.com","page":0,"clause":"3.1","confidence":0.85},
 {"key":"governing_law","value":"Laws of Zambia","quote":"governed by the laws of England","page":0,"clause":"9","confidence":0.9},
 {"key":"end_date","value":"2026-12-31","quote":"","page":0,"confidence":0.9}
]}`

type fakeAI struct {
	mu    sync.Mutex
	text  func(string) (string, error)
	media func(clients.MediaRequest) (string, error)
	mimes []string
}

func (f *fakeAI) Complete(_ context.Context, p string) (string, error) { return f.text(p) }
func (f *fakeAI) GenerateFromMedia(_ context.Context, r clients.MediaRequest) (string, error) {
	f.mu.Lock()
	f.mimes = append(f.mimes, r.MIME)
	f.mu.Unlock()
	if f.media == nil {
		return "", errors.New("no media")
	}
	return f.media(r)
}

type fakeFiles map[string][]byte

func (f fakeFiles) Read(_ string, path string) ([]byte, error) {
	b, ok := f[path]
	if !ok {
		return nil, errors.New("missing")
	}
	return b, nil
}

type mail struct {
	mu   sync.Mutex
	sent []string
}

func (m *mail) SendEmail(to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, to+"|"+subject+"|"+body)
	return nil
}

type env struct {
	t       *testing.T
	db      *gorm.DB
	svc     *contracts.Service
	ai      *fakeAI
	files   fakeFiles
	mail    *mail
	now     time.Time
	admin   profiles.Actor // may see contact details
	viewer  profiles.Actor // role user: contracts.view, no contact details, no access to restricted documents
	account models.Account
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tdb := testdb.New(t)
	if err := profiles.Migrate(tdb, nil); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := contracts.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: tdb, ai: &fakeAI{}, files: fakeFiles{}, mail: &mail{}, now: time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)}
	a := testdb.User(t, tdb, tenant, "admin")
	v := testdb.User(t, tdb, tenant, "user")
	if err := db.EnsureProfilePermissions(tdb, tenant); err != nil {
		t.Fatal(err)
	}
	if err := db.EnsureContractPermissions(tdb, tenant); err != nil {
		t.Fatal(err)
	}
	e.admin = profiles.Actor{UserID: a.ID, TenantID: tenant, User: &a, CanSeeSensitive: true}
	e.viewer = profiles.Actor{UserID: v.ID, TenantID: tenant, User: &v, CanSeeSensitive: false}
	e.account = models.Account{Name: "Mukuba Copper Ltd"}
	e.account.TenantID = tenant
	e.account.OwnerID = &a.ID
	if err := tdb.Create(&e.account).Error; err != nil {
		t.Fatal(err)
	}
	e.ai.text = func(string) (string, error) { return termsJSON, nil }
	e.svc = contracts.NewService(e.ai, e.files, e.mail, "https://app.example.test")
	e.svc.Now = func() time.Time { return e.now }
	e.svc.Background = func(f func()) { f() }
	return e
}

func (e *env) doc(name string, data []byte, visibility string) models.Document {
	e.t.Helper()
	path := "documents/" + uuid.NewString() + name[strings.LastIndex(name, "."):]
	e.files[path] = data
	d := models.Document{Title: "Services agreement", FileName: name, FilePath: path, DocumentType: "contract",
		OwnerID: e.admin.UserID, CreatedByID: e.admin.UserID, VisibilityLevel: visibility, Version: 1}
	d.TenantID = tenant
	if err := e.db.Create(&d).Error; err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) create(doc models.Document) *contracts.ContractView {
	e.t.Helper()
	c, err := e.svc.Create(e.db, e.admin, contracts.CreateInput{DocumentID: doc.ID, AccountID: e.account.ID, DealID: "DEAL-42"})
	if err != nil {
		e.t.Fatal(err)
	}
	v, err := e.svc.Detail(e.db, e.admin, c.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func termByKey(v *contracts.ContractView, key string) *contracts.TermView {
	for i := range v.Terms {
		if v.Terms[i].Key == key {
			return &v.Terms[i]
		}
	}
	return nil
}

func TestTextContractIsReadCheckedAndDated(t *testing.T) {
	e := newEnv(t)
	v := e.create(e.doc("agreement.txt", []byte(contractText), "public"))
	if v.Stage != contracts.StageDone || v.ReadMethod != contracts.ReadText || v.PageCount != 0 {
		t.Fatalf("read: %+v", v)
	}
	if termByKey(v, "end_date") != nil {
		t.Error("a term without a quote never appears")
	}
	gl := termByKey(v, "governing_law")
	if gl == nil || !gl.Uncertain || gl.QuoteFound {
		t.Errorf("a quote that is not in the file is flagged: %+v", gl)
	}
	cv := termByKey(v, "contract_value")
	if cv == nil || cv.Value != "ZMW 1250000.00" || cv.Citation != "clause 3.1" || cv.Review != contracts.ReviewPending {
		t.Errorf("value with citation: %+v", cv)
	}
	// dates follow from unreviewed values, and say so
	if v.EndDate == nil || *v.EndDate != "2026-12-31" || !v.EndWorkedOut || v.NoticeDeadline == nil || *v.NoticeDeadline != "2026-10-02" || v.DatesConfirmed {
		t.Errorf("dates: end %v notice %v confirmed %v", v.EndDate, v.NoticeDeadline, v.DatesConfirmed)
	}
	if v.Status != contracts.StatusActive || v.PendingCount == 0 {
		t.Errorf("status %s pending %d", v.Status, v.PendingCount)
	}
	var file models.Contract
	e.db.First(&file, "id = ?", v.ID)
	if len(file.FileHash) != 64 {
		t.Error("the file read is hashed")
	}
}

func TestReviewConfirmedValuesWinAndFeedSignals(t *testing.T) {
	e := newEnv(t)
	v := e.create(e.doc("agreement.txt", []byte(contractText), "public"))
	id := uuid.MustParse(v.ID)
	tid := func(key string) uuid.UUID { return uuid.MustParse(termByKey(v, key).ID) }
	for _, k := range []string{"start_date", "term_length", "renewal_type", "contract_value"} {
		if err := e.svc.ConfirmTerm(e.db, e.admin, id, tid(k)); err != nil {
			t.Fatal(k, err)
		}
	}
	if err := e.svc.EditTerm(e.db, e.admin, id, tid("notice_period"), "3 months"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.EditTerm(e.db, e.admin, id, tid("notice_period"), "soon"); err == nil {
		t.Error("a value that is not a duration is refused")
	}
	if err := e.svc.RejectTerm(e.db, e.admin, id, tid("governing_law")); err != nil {
		t.Fatal(err)
	}
	v, _ = e.svc.Detail(e.db, e.admin, id)
	if *v.NoticeDeadline != "2026-09-30" || !v.DatesConfirmed {
		t.Errorf("the edited notice period counts: %v %v", *v.NoticeDeadline, v.DatesConfirmed)
	}
	nl := termByKey(v, "notice_period")
	if nl.Review != contracts.ReviewEdited || nl.Value != "3 months" || nl.AIValue != "90 days" || nl.ReviewedBy == "" {
		t.Errorf("edited term keeps both values: %+v", nl)
	}

	var sigs []models.LeadSignal
	e.db.Where("contract_id = ?", id).Find(&sigs)
	got := map[string]models.LeadSignal{}
	for _, s := range sigs {
		got[s.Field] = s
	}
	cv, ok := got["contract_value"]
	if !ok || cv.SourceType != "CONTRACT" || cv.SourceTrust != 0.95 || cv.Category != contracts.CatFinancial || cv.CurrentUntil == nil ||
		cv.CurrentUntil.Format("2006-01-02") != "2026-12-31" || cv.AccountID == nil || *cv.AccountID != e.account.ID || cv.CaptureID != nil {
		t.Errorf("contract value signal: %+v", cv)
	}
	if _, ok := got["start_date"]; ok {
		t.Error("terms without a category are not signals")
	}
	if got["renewal_type"].Category != contracts.CatLongevity {
		t.Error("renewal is a longevity signal")
	}
	if _, ok := got["governing_law"]; ok {
		t.Error("a rejected term is not a signal")
	}
	// rejecting a confirmed term removes its signal
	if err := e.svc.RejectTerm(e.db, e.admin, id, tid("contract_value")); err != nil {
		t.Fatal(err)
	}
	var n int64
	e.db.Model(&models.LeadSignal{}).Where("contract_id = ? AND field = ?", id, "contract_value").Count(&n)
	if n != 0 {
		t.Error("signal removed")
	}
	// the company's signal list shows contract signals only to people who may open the contract
	csvc := captures.NewService(nil, nil, nil)
	list, err := csvc.Signals(e.db, e.admin, nil, &e.account.ID)
	if err != nil || len(list) == 0 || list[0].ContractID == "" {
		t.Fatalf("admin sees contract signals: %v %v", list, err)
	}
}

func TestScannedPDFIsTranscribedAndCitedByPage(t *testing.T) {
	e := newEnv(t)
	e.ai.media = func(r clients.MediaRequest) (string, error) {
		return `{"pages":[{"page":1,"text":"SERVICES AGREEMENT between Mukuba Copper Ltd and Zamsolar Ltd."},
		 {"page":2,"text":"2.1 The Agreement ends on 31 December 2026. Either party gives sixty (60) days notice."}]}`, nil
	}
	e.ai.text = func(p string) (string, error) {
		if !strings.Contains(p, "=== Page 2 ===") {
			t.Error("scanned pages are marked")
		}
		return `{"terms":[{"key":"end_date","value":"2026-12-31","quote":"The Agreement ends on 31 December 2026.","page":1,"clause":"2.1","confidence":0.9},
		 {"key":"notice_period","value":"60 days","quote":"Either party gives sixty (60) days notice.","page":2,"clause":"2.1","confidence":0.9}]}`, nil
	}
	v := e.create(e.doc("scan.pdf", []byte("%PDF-1.4\n% scanned image only\n"), "public"))
	if v.Stage != contracts.StageDone || v.ReadMethod != contracts.ReadScan || v.PageCount != 2 {
		t.Fatalf("scan: %+v", v)
	}
	if len(e.ai.mimes) != 1 || e.ai.mimes[0] != "application/pdf" {
		t.Errorf("the PDF went to the vision model: %v", e.ai.mimes)
	}
	if ed := termByKey(v, "end_date"); ed.Page != 2 || ed.Citation != "page 2, clause 2.1" || ed.Uncertain {
		t.Errorf("the page is where the quote is: %+v", ed)
	}
	if v.Status != contracts.StatusActive || *v.NoticeDeadline != "2026-11-01" {
		t.Errorf("status %s notice %v", v.Status, v.NoticeDeadline)
	}
}

func TestAFailedReadKeepsTheContractForManualEntry(t *testing.T) {
	e := newEnv(t)
	e.ai.text = func(string) (string, error) { return "", errors.New("provider down") }
	v := e.create(e.doc("agreement.txt", []byte(contractText), "public"))
	if v.Stage != contracts.StageFailed || v.Status != contracts.StatusNeedsTerms || v.StageMessage == "" {
		t.Fatalf("failed read: %+v", v)
	}
	id := uuid.MustParse(v.ID)
	if _, err := e.svc.AddTerm(e.db, e.admin, id, contracts.AddTermInput{Key: "end_date", Value: "2026-07-15", Clause: "2.1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddTerm(e.db, e.admin, id, contracts.AddTermInput{Key: "notice_period", Value: "30 days"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddTerm(e.db, e.admin, id, contracts.AddTermInput{Key: "risk_level", Value: "high"}); err == nil {
		t.Error("only known terms")
	}
	v, _ = e.svc.Detail(e.db, e.admin, id)
	if v.Status != contracts.StatusNoticeOpen || *v.NoticeDeadline != "2026-06-15" || !v.DatesConfirmed {
		t.Errorf("typed terms count as confirmed: %s %v", v.Status, v.NoticeDeadline)
	}
	if et := termByKey(v, "end_date"); et.Source != contracts.SourceUser || et.Review != contracts.ReviewConfirmed {
		t.Errorf("typed: %+v", et)
	}

	// with no AI at all the contract is saved straight away for manual entry
	e.svc.AI = nil
	v2 := e.create(e.doc("other.txt", []byte(contractText), "public"))
	if v2.Stage != contracts.StageFailed || v2.ReadMethod != contracts.ReadManual {
		t.Errorf("no AI: %+v", v2)
	}
}

func TestAccessFollowsTheDocumentAndMasksContactDetails(t *testing.T) {
	e := newEnv(t)
	restricted := e.create(e.doc("restricted.txt", []byte(contractText), "restricted"))
	open := e.create(e.doc("public.txt", []byte(contractText), "public"))
	if _, err := e.svc.Detail(e.db, e.viewer, uuid.MustParse(restricted.ID)); !errors.Is(err, contracts.ErrNotFound) {
		t.Errorf("a contract whose document the viewer may not open is not found: %v", err)
	}
	list, _ := e.svc.List(e.db, e.viewer, contracts.ListFilter{})
	if len(list) != 1 || list[0].ID != open.ID {
		t.Errorf("the list holds only contracts the viewer may open: %d", len(list))
	}
	v, err := e.svc.Detail(e.db, e.viewer, uuid.MustParse(open.ID))
	if err != nil {
		t.Fatal(err)
	}
	if pt := termByKey(v, "payment_terms"); strings.Contains(pt.Quote, "accounts@mukuba") {
		t.Errorf("contact details in quotes are masked: %s", pt.Quote)
	}
	if pt := termByKey(open, "payment_terms"); !strings.Contains(pt.Quote, "accounts@mukuba") {
		t.Error("people who may see contact details see them")
	}
	other := testdb.User(t, e.db, "tenant-b", "admin")
	if _, err := e.svc.Detail(e.db, profiles.Actor{UserID: other.ID, TenantID: "tenant-b", User: &other}, uuid.MustParse(open.ID)); err == nil {
		t.Error("another tenant never sees the contract")
	}
	var views int64
	e.db.Model(&models.AuditLog{}).Where("resource = ? AND action = ?", "contracts", "CONTRACT_VIEW").Count(&views)
	if views == 0 {
		t.Error("views are audited")
	}
}

func TestRereadKeepsReviewedTerms(t *testing.T) {
	e := newEnv(t)
	v := e.create(e.doc("agreement.txt", []byte(contractText), "public"))
	id := uuid.MustParse(v.ID)
	if err := e.svc.EditTerm(e.db, e.admin, id, uuid.MustParse(termByKey(v, "notice_period").ID), "3 months"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reread(e.db, e.admin, id); err != nil {
		t.Fatal(err)
	}
	v, _ = e.svc.Detail(e.db, e.admin, id)
	n := 0
	for _, tv := range v.Terms {
		if tv.Key == "notice_period" {
			n++
			if tv.Review == contracts.ReviewPending && !tv.Uncertain {
				t.Error("a new reading that differs from the confirmed value is flagged")
			}
		}
	}
	if n != 2 || *v.NoticeDeadline != "2026-09-30" {
		t.Errorf("the edited value still counts: %d %v", n, *v.NoticeDeadline)
	}
}

func TestRemindersGoOnceToPeopleWhoMayOpenTheContract(t *testing.T) {
	e := newEnv(t)
	v := e.create(e.doc("agreement.txt", []byte(contractText), "restricted"))
	// notice deadline 2026-10-02: 60 days before is 2026-08-03
	e.now = time.Date(2026, 8, 10, 6, 0, 0, 0, time.UTC)
	if n := e.svc.Sweep(e.db); n != 1 {
		t.Fatalf("one reminder for the admin (the viewer may not open the document): %d", n)
	}
	if n := e.svc.Sweep(e.db); n != 0 {
		t.Errorf("not sent twice: %d", n)
	}
	if len(e.mail.sent) != 1 || !strings.Contains(e.mail.sent[0], "2 Oct 2026") || !strings.Contains(e.mail.sent[0], "nobody has confirmed") ||
		!strings.Contains(e.mail.sent[0], "/admin/contracts/"+v.ID) {
		t.Errorf("email: %v", e.mail.sent)
	}
	alerts, unread, err := e.svc.MyAlerts(e.db, e.admin, 10)
	if err != nil || len(alerts) != 1 || unread != 1 || alerts[0].Kind != "NOTICE" || alerts[0].LeadDays != 60 {
		t.Fatalf("alerts: %+v %d %v", alerts, unread, err)
	}
	if err := e.svc.MarkAlertRead(e.db, e.viewer, uuid.MustParse(alerts[0].ID)); !errors.Is(err, contracts.ErrNotFound) {
		t.Error("only the owner of an alert can mark it read")
	}
	if err := e.svc.MarkAlertRead(e.db, e.admin, uuid.MustParse(alerts[0].ID)); err != nil {
		t.Fatal(err)
	}
	// the next window brings a new reminder
	e.now = time.Date(2026, 9, 5, 6, 0, 0, 0, time.UTC)
	if n := e.svc.Sweep(e.db); n != 1 {
		t.Errorf("30-day reminder: %d", n)
	}
	// after the end date an automatic renewal moves the dates on
	e.now = time.Date(2027, 1, 3, 6, 0, 0, 0, time.UTC)
	e.svc.Sweep(e.db)
	var c models.Contract
	e.db.First(&c, "id = ?", v.ID)
	if c.EndDate == nil || c.EndDate.Format("2006-01-02") != "2027-12-31" {
		t.Errorf("renewed end date: %v", c.EndDate)
	}
}

func TestQueuedContractsArePickedUpAfterARestart(t *testing.T) {
	e := newEnv(t)
	var started []func()
	e.svc.Background = func(f func()) { started = append(started, f) } // the process "restarts" before reading starts
	c, err := e.svc.Create(e.db, e.admin, contracts.CreateInput{DocumentID: e.doc("a.txt", []byte(contractText), "public").ID, AccountID: e.account.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Background = func(f func()) { f() }
	e.now = e.now.Add(e.svc.Timeout + 3*time.Minute)
	if n := e.svc.RequeueStale(e.db); n != 1 {
		t.Fatalf("requeued %d", n)
	}
	var got models.Contract
	e.db.First(&got, "id = ?", c.ID)
	if got.Stage != contracts.StageDone {
		t.Errorf("read after the restart: %s", got.Stage)
	}
}

func TestNoContractsOnMergedRecords(t *testing.T) {
	e := newEnv(t)
	other := models.Account{Name: "Merged away"}
	other.TenantID = tenant
	other.MergedIntoID = &e.account.ID
	e.db.Create(&other)
	if _, err := e.svc.Create(e.db, e.admin, contracts.CreateInput{DocumentID: e.doc("m.txt", []byte(contractText), "public").ID, AccountID: other.ID}); !errors.Is(err, contracts.ErrInvalid) {
		t.Errorf("a merged company is refused: %v", err)
	}
}
