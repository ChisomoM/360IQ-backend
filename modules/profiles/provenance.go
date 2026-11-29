package profiles

// Field status values.
const (
	StatusConfirmed   = "CONFIRMED"
	StatusAISuggested = "AI_SUGGESTED"
)

// Source types for field values.
const (
	SourceForm     = "FORM"
	SourceCard     = "CARD"
	SourceVoice    = "VOICE"
	SourceNote     = "NOTE"
	SourceResearch = "RESEARCH"
	SourceManual   = "MANUAL"
	SourceImport   = "IMPORT"
	SourceMerge    = "MERGE"
)

var validSources = map[string]bool{
	SourceForm: true, SourceCard: true, SourceVoice: true, SourceNote: true,
	SourceResearch: true, SourceManual: true, SourceImport: true,
}

// CurrentState describes the value currently applied to an entity field.
type CurrentState struct {
	HasValue   bool
	Status     string  // StatusConfirmed or StatusAISuggested (when HasValue)
	Confidence float64 // 0..1
	Cleared    bool    // a user deliberately emptied the field
	Legacy     bool    // the value has no provenance row (written before provenance existed)
}

// Incoming describes a value being offered for a field.
type Incoming struct {
	Status     string
	Confidence float64
}

// ShouldApply is the precedence rule for field values.
//
//   - A confirmed value always wins and replaces whatever is current.
//   - An AI suggestion fills an empty field, may replace a weaker AI suggestion,
//     and never replaces a confirmed value (it is stored but not applied).
func ShouldApply(cur CurrentState, in Incoming) bool {
	if in.Status == StatusConfirmed {
		return true
	}
	if !cur.HasValue {
		return true
	}
	if cur.Status == StatusConfirmed {
		return false
	}
	return in.Confidence > cur.Confidence
}

// ClampConfidence limits a confidence to 0..1.
func ClampConfidence(c float64) float64 {
	if c < 0 {
		return 0
	}
	if c > 1 {
		return 1
	}
	return c
}
