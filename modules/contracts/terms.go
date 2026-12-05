package contracts

// Kinds of term value. Each kind has one normalised form, so a value can be
// compared, sorted and turned into key dates.
const (
	KindDate     = "DATE"     // 2026-12-31
	KindDuration = "DURATION" // "90 days", "24 months", "2 years"
	KindAmount   = "AMOUNT"   // "ZMW 1250000.00" (currency code, then the amount)
	KindRenewal  = "RENEWAL"  // AUTO | MANUAL | NONE
	KindText     = "TEXT"     // a short plain summary of the clause
)

// Signal categories agreed for ValueIQ. A term with no category is not sent as a signal.
// TODO(ValueIQ owner): confirm these tags; they are kept in this one table so a change is one edit.
const (
	CatFinancial = "FINANCIAL"
	CatLongevity = "LONGEVITY"
	CatStrategic = "STRATEGIC"
	CatRisk      = "RISK"
)

// TermSpec describes one contract term ContractIQ reads.
type TermSpec struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Multi    bool   `json:"multi"`    // the contract may contain several (parties, termination rights)
	Category string `json:"category"` // signal category; "" = not a signal
	Hint     string `json:"-"`        // what the model should look for
}

// Terms is the list of terms, in the order they are shown.
var Terms = []TermSpec{
	{Key: "parties", Label: "Parties", Kind: KindText, Multi: true, Hint: "each party to the contract, by its legal name"},
	{Key: "start_date", Label: "Start date", Kind: KindDate, Hint: "the date the contract starts or takes effect"},
	{Key: "end_date", Label: "End date", Kind: KindDate, Hint: "the date the contract ends or expires, only if the contract states it"},
	{Key: "term_length", Label: "Term length", Kind: KindDuration, Category: CatLongevity, Hint: "how long the initial term runs"},
	{Key: "renewal_type", Label: "Renewal", Kind: KindRenewal, Category: CatLongevity, Hint: "AUTO if the contract renews by itself unless notice is given, MANUAL if the parties must agree to renew, NONE if it cannot be renewed"},
	{Key: "renewal_period", Label: "Renewal period", Kind: KindDuration, Category: CatLongevity, Hint: "how long each renewal lasts, only if the contract states it"},
	{Key: "notice_period", Label: "Notice period", Kind: KindDuration, Hint: "how much notice must be given before the end date to stop renewal or to terminate"},
	{Key: "termination_rights", Label: "Termination rights", Kind: KindText, Multi: true, Category: CatRisk, Hint: "who may end the contract early, and on what grounds"},
	{Key: "payment_terms", Label: "Payment terms", Kind: KindText, Category: CatFinancial, Hint: "when and how payment is due, e.g. 30 days from invoice"},
	{Key: "contract_value", Label: "Contract value", Kind: KindAmount, Category: CatFinancial, Hint: "the total value or fee of the contract"},
	{Key: "penalties", Label: "Penalties", Kind: KindText, Multi: true, Category: CatRisk, Hint: "penalties, service credits or liquidated damages"},
	{Key: "liability_limit", Label: "Liability limit", Kind: KindText, Category: CatRisk, Hint: "any cap or limit on liability, with the amount if stated"},
	{Key: "service_levels", Label: "Service levels", Kind: KindText, Multi: true, Category: CatStrategic, Hint: "service levels or performance standards that are promised"},
	{Key: "exclusivity", Label: "Exclusivity", Kind: KindText, Category: CatStrategic, Hint: "any exclusivity or non-compete commitment"},
	{Key: "governing_law", Label: "Governing law", Kind: KindText, Category: CatRisk, Hint: "the law that governs the contract and where disputes go"},
	{Key: TermSignedDate, Label: "Signed", Kind: KindDate, Category: CatLongevity, Hint: "the date the contract was signed by all parties, only if a signing date is written on it"},
}

// TermSignedDate is the date everyone signed. 360IQ e-signature confirms it on completion (see signing.go).
const TermSignedDate = "signed_date"

var termByKey = func() map[string]TermSpec {
	m := map[string]TermSpec{}
	for _, t := range Terms {
		m[t.Key] = t
	}
	return m
}()

// Spec returns the spec of a term key.
func Spec(key string) (TermSpec, bool) {
	t, ok := termByKey[key]
	return t, ok
}

// Review states of a term.
const (
	ReviewPending   = "PENDING"
	ReviewConfirmed = "CONFIRMED"
	ReviewEdited    = "EDITED"
	ReviewRejected  = "REJECTED"

	SourceAI   = "AI"
	SourceUser = "USER"
)

// UncertainBelow is the confidence under which a term is flagged for a check.
const UncertainBelow = 0.7

// Reading stages.
const (
	StageQueued      = "QUEUED"
	StageReading     = "READING"
	StageReadingScan = "READING_SCAN"
	StageExtracting  = "EXTRACTING"
	StageChecking    = "CHECKING"
	StageDone        = "DONE"
	StageFailed      = "FAILED"
)

// Read methods.
const (
	ReadText   = "TEXT"
	ReadScan   = "SCAN"
	ReadManual = "MANUAL"
)
