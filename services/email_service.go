package services

import (
	config "backend/pkg"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"mime"
	"net/smtp"
	"strconv"
	"strings"
)

type EmailService struct {
	cfg *config.Config
}

func NewEmailService(cfg *config.Config) *EmailService {
	return &EmailService{
		cfg: cfg,
	}
}

func (s *EmailService) SendEmail(to, subject, body string) error {
	return s.send(to, subject, body, "text/plain", nil)
}

func (s *EmailService) SendHTMLEmail(to, subject, htmlBody string) error {
	return s.send(to, subject, htmlBody, "text/html", nil)
}

// EmailAttachment is a file sent with an email.
type EmailAttachment struct {
	Name        string
	ContentType string
	Data        []byte
}

// SendHTMLEmailWithAttachments sends an HTML email with files attached.
func (s *EmailService) SendHTMLEmailWithAttachments(to, subject, htmlBody string, atts []EmailAttachment) error {
	return s.send(to, subject, htmlBody, "text/html", atts)
}

// headerSafe removes line breaks, so a value cannot add headers.
func headerSafe(v string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(v)
}

// logWithoutBody is what is logged when SMTP is not configured. Bodies can hold
// links, one-time codes and personal data, so only their length and a short
// hash are logged, never the text.
func logWithoutBody(to, subject, body string, atts int) {
	sum := sha256.Sum256([]byte(body))
	log.Printf("SMTP not configured, email not sent: to=%s subject=%q body_bytes=%d body_sha256=%s attachments=%d",
		to, subject, len(body), hex.EncodeToString(sum[:])[:12], atts)
}

func (s *EmailService) send(to, subject, body, contentType string, atts []EmailAttachment) error {
	to, subject = headerSafe(to), headerSafe(subject)
	// Skip if no config
	if s.cfg.SMTPHost == "" || s.cfg.SMTPPort == "" {
		logWithoutBody(to, subject, body, len(atts))
		return nil
	}

	port, _ := strconv.Atoi(s.cfg.SMTPPort)
	smtpAddr := fmt.Sprintf("%s:%s", s.cfg.SMTPHost, s.cfg.SMTPPort)

	// Setup Auth
	var auth smtp.Auth
	if s.cfg.SMTPUsername != "" && s.cfg.SMTPPassword != "" {
		auth = smtp.PlainAuth("", s.cfg.SMTPUsername, s.cfg.SMTPPassword, s.cfg.SMTPHost)
	}

	// Use the authenticated username as From — Gmail rejects a From address
	// that doesn't match the authenticated account.
	fromAddr := s.cfg.SMTPUsername
	if s.cfg.SMTPFromEmail != "" && s.cfg.SMTPFromEmail == s.cfg.SMTPUsername {
		fromAddr = s.cfg.SMTPFromEmail
	}

	message := buildMessage(fromAddr, to, subject, body, contentType, atts)

	if port == 465 {
		return s.sendSSL(smtpAddr, auth, fromAddr, []string{to}, message)
	}

	// Using standard smtp.SendMail which handles STARTTLS automatically for port 587
	return smtp.SendMail(smtpAddr, auth, fromAddr, []string{to}, message)
}

// buildMessage composes the email: a single part, or multipart/mixed with attachments.
func buildMessage(from, to, subject, body, contentType string, atts []EmailAttachment) []byte {
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", headerSafe(subject)) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(atts) == 0 {
		b.WriteString("Content-Type: " + contentType + "; charset=UTF-8\r\n\r\n")
		b.WriteString(body)
		return []byte(b.String())
	}
	sum := sha256.Sum256([]byte(subject + to + body))
	boundary := "=_360iq_" + hex.EncodeToString(sum[:12])
	b.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: " + contentType + "; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	b.WriteString(wrap76(base64.StdEncoding.EncodeToString([]byte(body))))
	for _, a := range atts {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		name := mime.QEncoding.Encode("utf-8", strings.ReplaceAll(headerSafe(a.Name), "\"", ""))
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString("Content-Type: " + ct + "; name=\"" + name + "\"\r\n")
		b.WriteString("Content-Disposition: attachment; filename=\"" + name + "\"\r\n")
		b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		b.WriteString(wrap76(base64.StdEncoding.EncodeToString(a.Data)))
	}
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String())
}

func wrap76(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
	return b.String()
}

func (s *EmailService) sendSSL(smtpAddr string, auth smtp.Auth, from string, to []string, message []byte) error {
	tlsConfig := &tls.Config{
		ServerName:         s.cfg.SMTPHost,
		InsecureSkipVerify: false,
	}

	conn, err := tls.Dial("tcp", smtpAddr, tlsConfig)
	if err != nil {
		return fmt.Errorf("failed to establish SSL connection: %w", err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, s.cfg.SMTPHost)
	if err != nil {
		return fmt.Errorf("failed to create SMTP client: %w", err)
	}
	defer client.Close()

	if auth != nil {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}
	}

	if err = client.Mail(from); err != nil {
		return fmt.Errorf("failed to set sender: %w", err)
	}

	for _, addr := range to {
		if err = client.Rcpt(addr); err != nil {
			return fmt.Errorf("failed to set recipient %s: %w", addr, err)
		}
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("failed to open data writer: %w", err)
	}

	_, err = w.Write(message)
	if err != nil {
		return fmt.Errorf("failed to write message: %w", err)
	}

	return w.Close()
}
