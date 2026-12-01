package esign

import (
	"fmt"
	"html"
	"strings"

	"backend/models"
)

// Emails are plain and calm: who sent what, what to do, and until when.
// Every value from a person is escaped.

func esc(s string) string { return html.EscapeString(s) }

func layout(heading, body, footer string) string {
	return `<!doctype html><html><body style="margin:0;padding:0;background:#f5f6f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1d2125">` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f5f6f7;padding:24px 12px"><tr><td align="center">` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border:1px solid #e3e5e8;border-radius:8px">` +
		`<tr><td style="padding:28px 28px 8px 28px"><h1 style="margin:0 0 12px 0;font-size:20px;line-height:1.3;font-weight:600">` + esc(heading) + `</h1>` + body + `</td></tr>` +
		`<tr><td style="padding:16px 28px 24px 28px;border-top:1px solid #eef0f2;font-size:12px;line-height:1.5;color:#626a73">` + footer + `</td></tr>` +
		`</table></td></tr></table></body></html>`
}

func para(s string) string {
	return `<p style="margin:0 0 14px 0;font-size:15px;line-height:1.55">` + s + `</p>`
}

func button(label, href string) string {
	return `<p style="margin:20px 0 22px 0"><a href="` + esc(href) + `" style="display:inline-block;background:#1f4fd1;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:12px 22px;border-radius:6px">` + esc(label) + `</a></p>`
}

func quote(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return `<div style="margin:0 0 16px 0;padding:12px 14px;background:#f5f6f7;border-left:3px solid #c9ced4;font-size:14px;line-height:1.5;white-space:pre-wrap">` + esc(s) + `</div>`
}

func from(env *models.ESignEnvelope, org string) string {
	if org != "" {
		return esc(env.SenderName) + " at " + esc(org)
	}
	return esc(env.SenderName)
}

const linkFooter = "This link is personal to you. Do not forward it: anyone with it could open the document. " +
	"Your name, email address, IP address and device are recorded as evidence of the signing; the signing page explains how they are used."

var actionWord = map[string]string{RoleSigner: "sign", RoleApprover: "approve", RoleViewer: "view"}
var actionButton = map[string]string{RoleSigner: "Review and sign", RoleApprover: "Review and approve", RoleViewer: "View document"}

func expiryLine(env *models.ESignEnvelope) string {
	if env.ExpiresAt == nil {
		return ""
	}
	return para("This request expires on <strong>" + fmtDate(*env.ExpiresAt) + "</strong>.")
}

func inviteMail(s *Service, env *models.ESignEnvelope, r *models.ESignRecipient, org, link string) Mail {
	verb := actionWord[r.Role]
	subject := fmt.Sprintf("%s asks you to %s: %s", env.SenderName, verb, env.Title)
	body := para("Hello "+esc(r.Name)+",") +
		para(from(env, org)+" has sent you <strong>"+esc(env.Title)+"</strong> to "+verb+".") +
		quote(env.Message) + expiryLine(env) + button(actionButton[r.Role], link)
	if env.VerifyMethod == VerifyEmailCode {
		body += para(`<span style="font-size:13px;color:#626a73">Before the document opens we will email a short code to this address, to check it is you.</span>`)
	} else if env.VerifyMethod == VerifyAccessCode {
		body += para(`<span style="font-size:13px;color:#626a73">You will need the access code ` + esc(env.SenderName) + ` gave you separately.</span>`)
	}
	return Mail{To: r.Email, Subject: subject, HTML: layout("Document to "+verb, body, esc(linkFooter)), TenantID: env.TenantID, EnvelopeID: env.ID, RecipientID: r.ID, Link: true}
}

func reminderMail(s *Service, env *models.ESignEnvelope, r *models.ESignRecipient, org, link string, warning bool) Mail {
	verb := actionWord[r.Role]
	subject := "Reminder: " + env.Title + " is waiting for you to " + verb
	heading := "A reminder"
	if warning {
		subject = "Expires soon: " + env.Title
		heading = "This request expires soon"
	}
	body := para("Hello "+esc(r.Name)+",") +
		para(from(env, org)+" is still waiting for you to "+verb+" <strong>"+esc(env.Title)+"</strong>.") +
		expiryLine(env) + button(actionButton[r.Role], link)
	return Mail{To: r.Email, Subject: subject, HTML: layout(heading, body, esc(linkFooter)), TenantID: env.TenantID, EnvelopeID: env.ID, RecipientID: r.ID, Link: true}
}

func codeMail(s *Service, env *models.ESignEnvelope, r *models.ESignRecipient, code string) Mail {
	body := para("Hello "+esc(r.Name)+",") +
		para("Your code to open <strong>"+esc(env.Title)+"</strong> is:") +
		`<p style="margin:8px 0 18px 0;font-size:28px;letter-spacing:6px;font-weight:700;font-family:Menlo,Consolas,monospace">` + esc(code) + `</p>` +
		para(fmt.Sprintf("It works for %d minutes. If you did not ask for it, you can ignore this email.", int(s.CodeTTL.Minutes())))
	return Mail{To: r.Email, Subject: "Your code to open " + env.Title, HTML: layout("Your one-time code", body, "Never share this code. 360IQ will not ask you for it by phone or message."), TenantID: env.TenantID, EnvelopeID: env.ID, RecipientID: r.ID}
}

func completedMail(s *Service, env *models.ESignEnvelope, r *models.ESignRecipient, org string, atts []Attachment, link string) Mail {
	body := para("Hello "+esc(r.Name)+",") +
		para("Everyone has signed <strong>"+esc(env.Title)+"</strong>, sent by "+from(env, org)+".")
	if len(atts) > 0 {
		body += para("The sealed copy is attached. Its last pages are the certificate of completion, with the full audit trail.")
	} else if link != "" {
		body += para("The sealed copy is too large to attach. Download it from your link:") + button("Download the signed copy", link)
	} else {
		body += para("The sealed copy is too large to attach. Ask " + esc(env.SenderName) + " for a copy.")
	}
	return Mail{To: r.Email, Subject: "Completed: " + env.Title, HTML: layout("Signed by everyone", body, "Keep this email: the attached file is your copy of the signed document."), Attachments: atts, TenantID: env.TenantID, EnvelopeID: env.ID, RecipientID: r.ID}
}

func closedMail(s *Service, env *models.ESignEnvelope, r *models.ESignRecipient, org, status, reason string) Mail {
	heading, line := "Request cancelled", from(env, org)+" has cancelled the request to sign <strong>"+esc(env.Title)+"</strong>. You do not need to do anything."
	if status == StatusDeclined {
		heading, line = "Request withdrawn", "The request to sign <strong>"+esc(env.Title)+"</strong> from "+from(env, org)+" has been withdrawn, because another person declined it. You do not need to do anything."
	}
	if status == StatusExpired {
		heading, line = "Request expired", "The request to sign <strong>"+esc(env.Title)+"</strong> from "+from(env, org)+" has expired. Contact "+esc(env.SenderName)+" if it is still needed."
	}
	body := para("Hello "+esc(r.Name)+",") + para(line) + quote(reason)
	return Mail{To: r.Email, Subject: heading + ": " + env.Title, HTML: layout(heading, body, "The link you received no longer opens the document."), TenantID: env.TenantID, EnvelopeID: env.ID, RecipientID: r.ID}
}

func senderMail(s *Service, env *models.ESignEnvelope, u models.User, kind, text string) Mail {
	link := s.FrontendURL + "/admin/documents/" + env.DocumentID.String() + "?signing=" + env.ID.String()
	if env.ContractID != nil {
		link = s.FrontendURL + "/admin/contracts/" + env.ContractID.String() + "?signing=" + env.ID.String()
	}
	subject := map[string]string{
		"SIGNED": "Signed", "APPROVED": "Approved", "DECLINED": "Declined", "REJECTED": "Rejected",
		"COMPLETED": "Completed", "EXPIRED": "Expired", "EXPIRY_WARNING": "Expires soon",
	}[kind]
	if subject == "" {
		subject = "Update"
	}
	body := para(esc(text)) + button("Open in 360IQ", link)
	return Mail{To: u.Email, Subject: subject + ": " + env.Title, HTML: layout(subject, body, "You sent this document for signature in 360IQ."), TenantID: env.TenantID, EnvelopeID: env.ID}
}
