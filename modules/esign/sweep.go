package esign

import (
	"log"
	"time"

	"backend/models"

	"gorm.io/gorm"
)

// SweepResult counts what one sweep did.
type SweepResult struct {
	Expired, Warned, Reminded, Sealed, Purged int
}

// Sweep runs on the background ticker: expiry, expiry warnings, automatic
// reminders, sealing that failed earlier, and the retention purge.
func (s *Service) Sweep(db *gorm.DB) SweepResult {
	var res SweepResult
	now := s.Now()

	var envs []models.ESignEnvelope
	clean(db).Where("status IN ?", ActiveStatuses).Order("expires_at ASC").Limit(500).Find(&envs)
	for _, e := range envs {
		var o outbox
		err := clean(db).Transaction(func(tx *gorm.DB) error {
			env, err := lockEnvelope(tx, e.TenantID, e.ID)
			if err != nil || !open(env) {
				return err
			}
			if env.ExpiresAt != nil && !now.Before(*env.ExpiresAt) {
				res.Expired++
				return s.expire(tx, env, &o)
			}
			recs, err := loadRecipients(tx, env.ID)
			if err != nil {
				return err
			}
			org := ""
			getOrg := func() string {
				if org == "" {
					org = orgName(tx, env.TenantID)
				}
				return org
			}
			warn := env.WarnDays > 0 && env.WarnedAt == nil && env.ExpiresAt != nil &&
				!now.Before(env.ExpiresAt.Add(-time.Duration(env.WarnDays)*24*time.Hour))
			if warn {
				if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Update("warned_at", now).Error; err != nil {
					return err
				}
				if err := s.event(tx, env, nil, system(), EvExpiryWarning, map[string]interface{}{"expires_at": env.ExpiresAt}); err != nil {
					return err
				}
				for i := range recs {
					r := &recs[i]
					if r.Role != RoleCC && (r.Status == RSent || r.Status == RViewed) {
						if err := s.remind(tx, env, r, &o, getOrg(), system(), true); err != nil {
							return err
						}
					}
				}
				res.Warned++
				return s.notifySender(tx, env, &o, "EXPIRY_WARNING", env.Title+" expires on "+fmtDate(*env.ExpiresAt)+" and is not signed by everyone yet.", true)
			}
			if env.RemindEvery <= 0 {
				return nil
			}
			every := time.Duration(env.RemindEvery) * 24 * time.Hour
			for i := range recs {
				r := &recs[i]
				if !acts(r.Role) || (r.Status != RSent && r.Status != RViewed) || r.Reminders >= s.MaxReminders {
					continue
				}
				last := r.NotifiedAt
				if r.LastRemindedAt != nil && (last == nil || r.LastRemindedAt.After(*last)) {
					last = r.LastRemindedAt
				}
				if last == nil || now.Sub(*last) < every {
					continue
				}
				if err := s.remind(tx, env, r, &o, getOrg(), system(), false); err != nil {
					return err
				}
				res.Reminded++
			}
			return nil
		})
		if err != nil {
			log.Printf("esign: sweep of %s: %v", e.ID, err)
			continue
		}
		s.flush(&o)
	}
	res.Sealed = s.requeueCompletion(db)
	res.Purged = s.Purge(db)
	return res
}

// requeueCompletion queues completion again for envelopes where everyone acted
// but a step is not done: the queue insert was lost, or a step failed.
func (s *Service) requeueCompletion(db *gorm.DB) int {
	var envs []models.ESignEnvelope
	clean(db).Where("completed_at IS NOT NULL AND completed_at < ? AND seal_attempts < ? AND ("+
		"status IN ? OR (status = ? AND (copies_sent_at IS NULL OR (contract_id IS NOT NULL AND contract_done_at IS NULL))))",
		s.Now().Add(-2*time.Minute), s.MaxSealAttempts, ActiveStatuses, StatusCompleted).Limit(100).Find(&envs)
	for _, e := range envs {
		s.queueComplete(e.TenantID, e.ID)
	}
	return len(envs)
}

// Purge removes the personal data of envelopes past their retention date.
// Each event keeps its chain hash and its personal hash, and its personal
// fields are replaced with a fixed marker, so the trail still verifies. The
// sealed PDF is a document version and follows document retention.
func (s *Service) Purge(db *gorm.DB) int {
	now := s.Now()
	var envs []models.ESignEnvelope
	clean(db).Where("purge_after IS NOT NULL AND purge_after <= ? AND purged_at IS NULL", now).Limit(200).Find(&envs)
	n := 0
	for _, e := range envs {
		err := clean(db).Transaction(func(tx *gorm.DB) error {
			if _, err := lockEnvelope(tx, e.TenantID, e.ID); err != nil {
				return err
			}
			if err := clean(tx).Model(&models.ESignRecipient{}).Where("envelope_id = ?", e.ID).Updates(map[string]interface{}{
				"name": PurgedMarker, "email": PurgedMarker, "decline_reason": "", "signature_image": "", "initials_image": "",
				"sign_ip": "", "sign_device": "", "token_hash": "", "access_code_hash": "", "session_hash": "", "code_hash": "",
			}).Error; err != nil {
				return err
			}
			if err := clean(tx).Model(&models.ESignEvent{}).Where("envelope_id = ? AND actor_kind <> ?", e.ID, "SENDER").Updates(map[string]interface{}{
				"actor_name": PurgedMarker, "actor_email": PurgedMarker, "ip": PurgedMarker, "device": PurgedMarker, "details": `"` + PurgedMarker + `"`, "purged": true,
			}).Error; err != nil {
				return err
			}
			if err := clean(tx).Model(&models.ESignEvent{}).Where("envelope_id = ? AND actor_kind = ?", e.ID, "SENDER").Updates(map[string]interface{}{
				"details": `"` + PurgedMarker + `"`, "purged": true, // sender actions can name recipients (email replaced)
			}).Error; err != nil {
				return err
			}
			return clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", e.ID).Updates(map[string]interface{}{"purged_at": now, "message": "", "cancel_reason": ""}).Error
		})
		if err != nil {
			log.Printf("esign: purge of %s: %v", e.ID, err)
			continue
		}
		n++
	}
	return n
}
