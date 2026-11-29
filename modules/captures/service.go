package captures

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"backend/internal/llm"
	"backend/internal/stt"
	"backend/models"
	"backend/modules/profiles"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Defaults.
const (
	// RetainFailedAudioFor is kept for compatibility and no longer purges
	// anything: a recording whose transcription failed stays until it is
	// transcribed (by the AI or by hand), the capture is finished by hand, or
	// it is rejected. A person may be the only one who can listen to it.
	RetainFailedAudioFor = 24 * time.Hour
	orphanBlobAge        = 24 * time.Hour
	maxOrphansPerSweep   = 25
	processTimeout       = 150 * time.Second
	staleProcessing      = 6 * time.Minute
	maxAttempts          = 5
)

// Service holds the dependencies of CaptureIQ. LLM reads notes, transcripts and
// card images (Claude); STT turns recordings into text. Either may be nil when
// not configured; captures are then preserved and finished by hand.
type Service struct {
	LLM               llm.Client
	STT               stt.Transcriber
	Blobs             BlobStore
	Now               func() time.Time
	RetainFailedAudio time.Duration
	// KeyPrefix names this environment or instance in the shared bucket; the orphan sweep only looks under it.
	KeyPrefix      string
	ProcessTimeout time.Duration
}

// AIAvailable reports whether a model is configured to read captures.
func (s *Service) AIAvailable() bool { return s.LLM != nil && s.LLM.Configured() }

// VoiceAvailable reports whether voice capture works: a transcription server
// is available, a model can read the transcript, and files can be stored.
// Without all three the app should not offer voice capture.
func (s *Service) VoiceAvailable() bool {
	return s.STT != nil && s.STT.Available() && s.AIAvailable() && s.Blobs != nil
}

// NewService returns a service. client, transcriber and blobs may be nil
// (pass an untyped nil, not a nil pointer inside the interface).
func NewService(client llm.Client, transcriber stt.Transcriber, blobs BlobStore) *Service {
	return &Service{LLM: client, STT: transcriber, Blobs: blobs, Now: func() time.Time { return time.Now().UTC() }, RetainFailedAudio: RetainFailedAudioFor, ProcessTimeout: processTimeout}
}

func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// audit writes an audit row that names fields and identifiers but never values.
func audit(tx *gorm.DB, actor profiles.Actor, action string, id uuid.UUID, details map[string]interface{}) error {
	b, _ := json.Marshal(details)
	return clean(tx).Create(&models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		UserID:          actor.UserID, Action: action, Resource: "captures", ResourceID: id.String(), Details: string(b),
	}).Error
}

var clientKeyRe = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// CreateInput is a new AI capture (card, voice or note).
type CreateInput struct {
	Method       string
	ClientKey    string // makes the call idempotent; the web app sends one per attempt
	EventName    string
	Text         string // NOTE
	Dictated     bool   // NOTE typed by voice dictation in the browser
	Data         []byte // CARD, VOICE
	DeclaredMIME string
	TZOffset     int
}

func cleanEvent(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if profiles.ContainsMask(s) {
		return ""
	}
	if utf8.RuneCountInString(s) > 120 {
		s = string([]rune(s)[:120])
	}
	return s
}

// contentHash identifies what a client key was used for, so the same key with
// different content is refused instead of silently returning the old capture.
func contentHash(method, event, text string, data []byte) string {
	h := sha256.New()
	for _, p := range []string{method, event, text} {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

var captureNS = uuid.MustParse("6ba7b811-9dad-11d1-80b4-00c04fd430c8")

// Create stores a new AI capture in status PROCESSING and, for files, keeps the
// file. It does not call the AI. It returns existing=true when this client key was
// already used by this user (a double tap or a retried request), in which case
// the earlier capture is returned unchanged.
//
// A file is stored before the row is inserted, so an acknowledged capture
// always has its file. The id and file name derive from the client key, so a
// retry after a crash overwrites the same object and leaves no orphan; files
// whose row never appeared are removed by PurgeOrphanBlobs. A row is never
// hard-deleted.
func (s *Service) Create(db *gorm.DB, actor profiles.Actor, in CreateInput) (c *models.Capture, existing bool, err error) {
	if in.ClientKey != "" && !clientKeyRe.MatchString(in.ClientKey) {
		return nil, false, invalid("invalid client key")
	}
	row := models.Capture{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		CreatedBy:       actor.UserID, ClientKey: in.ClientKey, Method: in.Method, Status: StatusProcessing,
		EventName: cleanEvent(in.EventName), Dictated: in.Dictated, AIStatus: AINone,
		TZOffset: clampTZ(in.TZOffset),
	}
	row.ID = uuid.New()
	if in.ClientKey != "" {
		row.ID = uuid.NewSHA1(captureNS, []byte(actor.TenantID+"|"+actor.UserID.String()+"|"+in.ClientKey))
	}
	var mime string
	switch in.Method {
	case MethodNote:
		text := strings.TrimSpace(in.Text)
		if text == "" {
			return nil, false, invalid("write or dictate something first")
		}
		if utf8.RuneCountInString(text) > maxNoteRunes {
			return nil, false, invalid("the note is too long (limit %d characters)", maxNoteRunes)
		}
		row.RawText = text
	case MethodCard, MethodVoice:
		if s.Blobs == nil {
			return nil, false, ErrUnavailable
		}
		kind, m, verr := ValidateMedia(in.Method, in.DeclaredMIME, in.Data)
		if verr != nil {
			return nil, false, verr
		}
		mime = m
		row.MediaKind, row.MediaMIME, row.MediaSize = kind, m, int64(len(in.Data))
	default:
		return nil, false, invalid("unknown capture method")
	}
	row.ContentHash = contentHash(in.Method, row.EventName, row.RawText, in.Data)
	if mime != "" {
		// the hash in the name keeps a second request with other content from overwriting this file
		row.MediaKey = s.KeyPrefix + blobKey(actor.TenantID, row.ID.String()+"-"+row.ContentHash[:12], mime)
	}

	// reuse is the answer for a repeated client key: the stored capture, or a
	// conflict when the key was used for something else.
	reuse := func(q *gorm.DB) (*models.Capture, error) {
		var prev models.Capture
		if err := clean(q).Where("tenant_id = ? AND created_by = ? AND client_key = ?", actor.TenantID, actor.UserID, in.ClientKey).First(&prev).Error; err != nil {
			return nil, nil
		}
		if prev.ContentHash != "" && prev.ContentHash != row.ContentHash {
			return nil, conflict("this request id was already used for different content; start a new capture")
		}
		return &prev, nil
	}
	if in.ClientKey != "" {
		prev, rerr := reuse(db)
		if rerr != nil {
			return nil, false, rerr
		}
		if prev != nil {
			return prev, true, nil
		}
	}
	stored := false
	if mime != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		perr := s.Blobs.Put(ctx, row.MediaKey, mime, in.Data)
		cancel()
		if perr != nil {
			return nil, false, ErrUnavailable
		}
		stored = true
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		if in.ClientKey != "" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?), hashtext(?))", actor.TenantID, "capture:"+actor.UserID.String()+":"+in.ClientKey).Error; err != nil {
				return err
			}
			prev, rerr := reuse(tx)
			if rerr != nil {
				return rerr
			}
			if prev != nil {
				c, existing = prev, true
				return nil
			}
		}
		if err := clean(tx).Create(&row).Error; err != nil {
			return err
		}
		c = &row
		return audit(tx, actor, "CAPTURE_CREATE", row.ID, map[string]interface{}{"method": row.Method, "has_event": row.EventName != ""})
	})
	if stored && (err != nil || existing) && (c == nil || c.MediaKey != row.MediaKey) {
		// our file belongs to no capture: remove it (a failure is left to PurgeOrphanBlobs)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = s.Blobs.Delete(ctx, row.MediaKey)
		cancel()
	}
	if err != nil {
		return nil, false, err
	}
	return c, existing, nil
}

func clampTZ(m int) int {
	if m < -14*60 || m > 14*60 {
		return 0
	}
	return m
}

// Submit creates a capture and runs the AI on it before returning.
func (s *Service) Submit(db *gorm.DB, actor profiles.Actor, in CreateInput) (*models.Capture, error) {
	c, existing, err := s.Create(db, actor, in)
	if err != nil {
		return nil, err
	}
	if !existing {
		s.process(db, c)
		return s.load(db, actor.TenantID, c.ID)
	}
	return c, nil
}

func (s *Service) load(db *gorm.DB, tenant string, id uuid.UUID) (*models.Capture, error) {
	var c models.Capture
	if err := clean(db).Where("tenant_id = ? AND id = ?", tenant, id).First(&c).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

// Retry runs the AI again on a capture whose AI step failed.
func (s *Service) Retry(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*models.Capture, error) {
	s.reapStale(db, actor.TenantID)
	c, err := s.load(db, actor.TenantID, id)
	if err != nil {
		return nil, err
	}
	if c.AIAttempts >= maxAttempts {
		return nil, conflict("this capture has been retried too many times; finish it by hand")
	}
	res := clean(db).Model(&models.Capture{}).Where("tenant_id = ? AND id = ? AND status = ?", actor.TenantID, id, StatusAIFailed).
		Updates(map[string]interface{}{"status": StatusProcessing, "updated_at": s.Now()})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, conflict("this capture is not waiting for a retry")
	}
	if err := audit(db, actor, "CAPTURE_RETRY", id, map[string]interface{}{"attempt": c.AIAttempts + 1}); err != nil {
		return nil, err
	}
	c.Status = StatusProcessing
	s.process(db, c)
	return s.load(db, actor.TenantID, id)
}

// reapStale marks captures whose processing was interrupted (a restart) as failed so they can be retried.
func (s *Service) reapStale(db *gorm.DB, tenant string) {
	clean(db).Model(&models.Capture{}).
		Where("tenant_id = ? AND status = ? AND updated_at < ?", tenant, StatusProcessing, s.Now().Add(-staleProcessing)).
		Updates(map[string]interface{}{"status": StatusAIFailed, "ai_status": AIFailed, "ai_error": "interrupted"})
}

// process runs the AI steps and stores the outcome. It never returns an error:
// every failure leaves the capture AI_FAILED with the raw material intact.
//
// Every write is conditioned on the capture still being PROCESSING for this
// attempt, so a result that arrives after the capture was rejected, reaped or
// retried is discarded instead of resurrecting it.
func (s *Service) process(db *gorm.DB, c *models.Capture) {
	ctx, cancel := context.WithTimeout(context.Background(), s.ProcessTimeout)
	defer cancel()
	var attempt int
	clean(db).Raw("UPDATE captures SET ai_attempts = ai_attempts + 1 WHERE id = ? AND status = ? RETURNING ai_attempts", c.ID, StatusProcessing).Scan(&attempt)
	if attempt == 0 {
		return // no longer processing
	}
	mine := func() *gorm.DB {
		return clean(db).Model(&models.Capture{}).Where("id = ? AND status = ? AND ai_attempts = ?", c.ID, StatusProcessing, attempt)
	}

	fail := func(code, aiStatus string) {
		mine().Updates(map[string]interface{}{
			"status": StatusAIFailed, "ai_status": aiStatus, "ai_error": code, "updated_at": s.Now(),
		})
	}
	if !s.AIAvailable() {
		fail("not_configured", AIUnavailable)
		return
	}

	var ext *Extraction
	var err error
	switch c.Method {
	case MethodCard:
		ext, err = s.readCard(ctx, c)
	case MethodVoice:
		ext, err = s.readVoice(ctx, db, c, mine)
	case MethodNote:
		ext, err = s.extractFields(ctx, c, "captures.extract_note", MethodNote, 0,
			anthropic.NewBetaTextBlock(textPrompt(MethodNote, c.RawText)))
	default:
		err = ErrInvalidOutput
	}
	if errors.Is(err, errSuperseded) {
		return
	}
	if err != nil {
		code := classify(err)
		if code == "transcription_unavailable" {
			fail(code, AIUnavailable)
		} else {
			fail(code, AIFailed)
		}
		return
	}
	b, _ := json.Marshal(ext)
	mine().Updates(map[string]interface{}{
		"status": StatusNeedsReview, "ai_status": AIOK, "ai_error": "", "extraction": string(b), "updated_at": s.Now(),
	})
}

// errSuperseded means the capture changed (rejected, retried) while the AI worked.
var errSuperseded = errors.New("capture changed during processing")

// classify turns an error into the short code stored on the capture. The code
// never carries content. New codes beyond the original set: refused (the model
// declined), transcription_unavailable (no speech-to-text server) and
// too_large (the recording or transcript is over the limit).
func classify(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrInvalidOutput):
		return "invalid_output"
	case errors.Is(err, ErrNoSpeech):
		return "no_speech"
	case errors.Is(err, stt.ErrUnavailable):
		return "transcription_unavailable"
	case errors.Is(err, stt.ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrBlobMissing):
		return "media_missing"
	}
	switch llm.KindOf(err) {
	case llm.KindRefusal:
		return "refused"
	case llm.KindNotConfigured:
		return "not_configured"
	case llm.KindCancelled:
		return "timeout"
	}
	return "provider_error"
}

func (s *Service) readCard(ctx context.Context, c *models.Capture) (*Extraction, error) {
	data, err := s.Blobs.Get(ctx, c.MediaKey)
	if err != nil {
		return nil, ErrBlobMissing
	}
	img := anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
		Data:      base64.StdEncoding.EncodeToString(data),
		MediaType: anthropic.BetaBase64ImageSourceMediaType(c.MediaMIME),
	})
	return s.extractFields(ctx, c, "captures.extract_card", MethodCard, 0, img, anthropic.NewBetaTextBlock(cardPrompt()))
}

// readVoice transcribes (unless a transcript already exists from an earlier
// attempt), stores the transcript, deletes the audio, then extracts fields from
// the transcript. The audio is gone before extraction starts, so a failure in
// extraction never leaves it behind.
func (s *Service) readVoice(ctx context.Context, db *gorm.DB, c *models.Capture, mine func() *gorm.DB) (*Extraction, error) {
	var segs []Segment
	if c.RawText != "" && c.Segments != "" {
		_ = json.Unmarshal([]byte(c.Segments), &segs)
	}
	if len(segs) == 0 {
		data, err := s.Blobs.Get(ctx, c.MediaKey)
		if err != nil {
			return nil, ErrBlobMissing
		}
		if s.STT == nil {
			return nil, stt.ErrUnavailable
		}
		tr, err := s.STT.Transcribe(ctx, stt.Audio{MIME: c.MediaMIME, Data: data})
		if err != nil {
			return nil, err
		}
		if segs, err = segmentsFromTranscript(tr); err != nil {
			return nil, err
		}
		sb, _ := json.Marshal(segs)
		res := mine().Updates(map[string]interface{}{"raw_text": transcriptLines(segs), "segments": string(sb)})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			return nil, errSuperseded
		}
	}
	_ = s.removeMedia(ctx, db, c.ID) // best effort here; the sweeper retries any failure
	return s.extractFields(ctx, c, "captures.extract_voice", MethodVoice, maxStart(segs),
		anthropic.NewBetaTextBlock(textPrompt(MethodVoice, transcriptLines(segs))))
}

// removeMedia deletes a capture's file and verifies it is gone before recording
// the deletion. If the delete or the check fails, the capture keeps its key and
// is scheduled for the sweeper (PurgeDueMedia) to try again.
func (s *Service) removeMedia(ctx context.Context, db *gorm.DB, id uuid.UUID) error {
	var c models.Capture
	if err := clean(db).Where("id = ?", id).First(&c).Error; err != nil {
		return err
	}
	if c.MediaKey == "" || c.MediaDeletedAt != nil {
		return nil
	}
	if s.Blobs == nil {
		return ErrUnavailable
	}
	derr := s.Blobs.Delete(ctx, c.MediaKey)
	exists, cerr := s.Blobs.Exists(ctx, c.MediaKey)
	if derr == nil && cerr == nil && !exists {
		now := s.Now()
		return clean(db).Model(&models.Capture{}).Where("id = ?", id).Updates(map[string]interface{}{
			"media_key": "", "media_deleted_at": now, "media_delete_after": nil,
		}).Error
	}
	retry := s.Now().Add(time.Duration(c.MediaDeleteAttempts+1) * 5 * time.Minute)
	clean(db).Model(&models.Capture{}).Where("id = ?", id).Updates(map[string]interface{}{
		"media_delete_attempts": gorm.Expr("media_delete_attempts + 1"), "media_delete_after": retry,
	})
	if derr != nil {
		return derr
	}
	if cerr != nil {
		return cerr
	}
	return errors.New("file still present after delete")
}

// PurgeDueMedia deletes files whose deletion is due: those of rejected or
// confirmed captures and of transcribed recordings whose first delete failed.
// Recordings awaiting a transcript are never due. A failed deletion is retried
// with backoff. It works across tenants; run it from a timer.
func (s *Service) PurgeDueMedia(db *gorm.DB) (removed, failed int) {
	var due []models.Capture
	clean(db).Where("media_key <> '' AND media_deleted_at IS NULL AND media_delete_after IS NOT NULL AND media_delete_after <= ?", s.Now()).
		Order("media_delete_after").Limit(200).Find(&due)
	for _, c := range due {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := s.removeMedia(ctx, db, c.ID); err != nil {
			failed++
		} else {
			removed++
		}
		cancel()
	}
	return removed, failed
}

// ---- reject, draft ----

// DraftField is one review decision on a field.
type DraftField struct {
	ID        string `json:"id"`
	Key       string `json:"key,omitempty"`
	Action    string `json:"action"` // accept | edit | reject
	Value     string `json:"value,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
}

// EntityChoice is the reviewer's choice for the person or company.
type EntityChoice struct {
	Action string `json:"action"` // "" (automatic) | link | create | skip
	ID     string `json:"id,omitempty"`
	// Pick says the reviewer deliberately chose a record that is not among the
	// current duplicate candidates. Without it a link must target a current candidate.
	Pick bool `json:"pick,omitempty"`
}

// Draft is the reviewer's saved work, applied on confirm.
type Draft struct {
	Fields  []DraftField `json:"fields"`
	Person  EntityChoice `json:"person"`
	Company EntityChoice `json:"company"`
}

// SaveDraft stores the reviewer's edits without touching any profile.
func (s *Service) SaveDraft(db *gorm.DB, actor profiles.Actor, id uuid.UUID, d Draft) error {
	if err := validateDraft(d); err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		var c models.Capture
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&c).Error; err != nil {
			return ErrNotFound
		}
		if c.Status != StatusNeedsReview && c.Status != StatusAIFailed {
			return conflict("this capture is already %s", strings.ToLower(c.Status))
		}
		b, _ := json.Marshal(d)
		if err := clean(tx).Model(&c).Update("review", string(b)).Error; err != nil {
			return err
		}
		ids := []string{}
		for _, f := range d.Fields {
			ids = append(ids, f.ID+":"+f.Action)
		}
		return audit(tx, actor, "CAPTURE_EDIT", id, map[string]interface{}{"decisions": ids})
	})
}

// Reject discards a capture: nothing reaches a profile, the file is deleted and
// the content (transcript, text and proposed values) is cleared.
func (s *Service) Reject(db *gorm.DB, actor profiles.Actor, id uuid.UUID) error {
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		var c models.Capture
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&c).Error; err != nil {
			return ErrNotFound
		}
		if c.Status == StatusRejected {
			return nil
		}
		if c.Status == StatusConfirmed {
			return conflict("this capture was already confirmed")
		}
		now := s.Now()
		u := actor.UserID
		if err := clean(tx).Model(&c).Updates(map[string]interface{}{
			"status": StatusRejected, "rejected_at": now, "rejected_by": &u,
			"raw_text": "", "segments": "", "extraction": "", "review": "",
			"media_delete_after": now,
		}).Error; err != nil {
			return err
		}
		return audit(tx, actor, "CAPTURE_REJECT", id, map[string]interface{}{"method": c.Method})
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = s.removeMedia(ctx, db, id) // a failure is retried by PurgeDueMedia (media_delete_after is already due)
	return nil
}

func validateDraft(d Draft) error {
	if len(d.Fields) > 100 {
		return invalid("too many fields")
	}
	for _, f := range d.Fields {
		if f.Action != "accept" && f.Action != "edit" && f.Action != "reject" {
			return invalid("invalid action %q", f.Action)
		}
		if f.Key != "" {
			if _, ok := fieldByKey[f.Key]; !ok {
				return invalid("unknown field %q", f.Key)
			}
		}
	}
	for _, c := range []EntityChoice{d.Person, d.Company} {
		switch c.Action {
		case "", "link", "create", "skip":
		default:
			return invalid("invalid choice %q", c.Action)
		}
		if c.Action == "link" {
			if _, err := uuid.Parse(c.ID); err != nil {
				return invalid("choose which record to link to")
			}
		}
	}
	return nil
}

// SetTranscript lets the user type the transcript of a recording the AI could
// not transcribe. The transcript replaces nothing the AI wrote (there is none),
// the recording is then deleted, and when an AI is configured the fields are
// extracted from the typed text.
func (s *Service) SetTranscript(db *gorm.DB, actor profiles.Actor, id uuid.UUID, text string) (*models.Capture, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, invalid("type what was said first")
	}
	if utf8.RuneCountInString(text) > maxNoteRunes*4 {
		return nil, invalid("the transcript is too long")
	}
	var segs []Segment
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			segs = append(segs, Segment{Start: 0, Text: line})
		}
	}
	sb, _ := json.Marshal(segs)
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		var c models.Capture
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&c).Error; err != nil {
			return ErrNotFound
		}
		if c.Method != MethodVoice {
			return conflict("only a voice capture takes a transcript")
		}
		if c.Status != StatusAIFailed && c.Status != StatusNeedsReview {
			return conflict("this capture is already %s", strings.ToLower(c.Status))
		}
		if err := clean(tx).Model(&models.Capture{}).Where("id = ?", id).Updates(map[string]interface{}{
			"raw_text": transcriptLines(segs), "segments": string(sb), "media_delete_after": s.Now(), "updated_at": s.Now(),
		}).Error; err != nil {
			return err
		}
		return audit(tx, actor, "CAPTURE_TRANSCRIPT", id, map[string]interface{}{"lines": len(segs)})
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	_ = s.removeMedia(ctx, db, id)
	cancel()
	c, err := s.load(db, actor.TenantID, id)
	if err != nil {
		return nil, err
	}
	if s.AIAvailable() && c.Status == StatusAIFailed && c.AIAttempts < maxAttempts {
		res := clean(db).Model(&models.Capture{}).Where("id = ? AND status = ?", id, StatusAIFailed).
			Updates(map[string]interface{}{"status": StatusProcessing, "updated_at": s.Now()})
		if res.Error == nil && res.RowsAffected == 1 {
			c.Status = StatusProcessing
			s.process(db, c)
			return s.load(db, actor.TenantID, id)
		}
	}
	return c, nil
}

// PurgeOrphanBlobs removes stored files that no capture refers to, such as one
// uploaded just before a crash. Files younger than a day are left alone: their
// capture may still be about to be written. It needs a store that can list.
func (s *Service) PurgeOrphanBlobs(db *gorm.DB) (removed int) {
	l, ok := s.Blobs.(BlobLister)
	if !ok {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	prefix := s.KeyPrefix + "captures/"
	infos, err := l.List(ctx, prefix)
	if err != nil || len(infos) == 0 {
		return 0
	}
	// every key any capture (even a deleted one) refers to, in ONE query that must succeed.
	// Any error stops the sweep: a failed lookup must never read as "nothing refers to this file".
	var refs []string
	if err := clean(db).Unscoped().Model(&models.Capture{}).Where("media_key <> ''").Pluck("media_key", &refs).Error; err != nil {
		return 0
	}
	if len(refs) == 0 {
		return 0 // a store with files and a database with none is a wrong database, not a store of orphans
	}
	referenced := make(map[string]bool, len(refs))
	for _, k := range refs {
		referenced[k] = true
	}
	var orphans []string
	for _, in := range infos {
		if !strings.HasPrefix(in.Key, prefix) || referenced[in.Key] || s.Now().Sub(in.Modified) < orphanBlobAge {
			continue
		}
		orphans = append(orphans, in.Key)
	}
	// a healthy store has few orphans; many means something is wrong, so a person should look
	if len(orphans) > maxOrphansPerSweep || (len(infos) >= 20 && len(orphans)*5 > len(infos)) {
		return 0
	}
	for _, k := range orphans {
		// check again just before deleting: a capture may have been created since the list was read
		var n int64
		if err := clean(db).Unscoped().Model(&models.Capture{}).Where("media_key = ?", k).Count(&n).Error; err != nil {
			return removed
		}
		if n > 0 {
			continue
		}
		if s.Blobs.Delete(ctx, k) == nil {
			removed++
		}
	}
	return removed
}
