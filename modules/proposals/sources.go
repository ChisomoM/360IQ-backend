package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"backend/models"

	"gorm.io/gorm"
)

// SourcesByKind sends each piece of evidence to the SourceText registered for
// its kind. A kind with no registered source is reported as unavailable, so
// the quote is kept with a warning. Example wiring:
//
//	proposals.SourcesByKind{
//		proposals.EvidenceWeb:      proposals.StepSource{},
//		proposals.EvidenceDocument: docknowService,
//	}
type SourcesByKind map[string]SourceText

// Text implements SourceText.
func (m SourcesByKind) Text(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error) {
	src, ok := m[ev.Kind]
	if !ok || src == nil {
		return "", false, nil
	}
	return src.Text(ctx, db, tenantID, ev)
}

// StepSource implements SourceText for WEB evidence. It reads the agent step
// named by Evidence.StepID (in the same tenant) and returns the text of its
// Response: every string value of the JSON, one per line, or the raw response
// when it is not JSON. Other kinds, evidence without a step, a missing step or
// an empty response are reported as unavailable.
type StepSource struct{}

// Text implements SourceText.
func (StepSource) Text(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error) {
	if ev.Kind != EvidenceWeb || ev.StepID == nil {
		return "", false, nil
	}
	var step models.AgentStep
	err := clean(db).WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, *ev.StepID).First(&step).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	text := stepText(step.Response)
	if strings.TrimSpace(text) == "" {
		return "", false, nil
	}
	return text, true, nil
}

// stepText turns a stored step response into searchable text.
func stepText(response string) string {
	if strings.TrimSpace(response) == "" {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal([]byte(response), &v); err != nil {
		return response
	}
	var parts []string
	var walk func(interface{})
	walk = func(x interface{}) {
		switch t := x.(type) {
		case string:
			parts = append(parts, t)
		case []interface{}:
			for _, e := range t {
				walk(e)
			}
		case map[string]interface{}:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	return strings.Join(parts, "\n")
}
