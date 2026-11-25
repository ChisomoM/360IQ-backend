package services

import (
	config "backend/pkg"
	"crypto/tls"
	"fmt"
	"log"
	"net/smtp"
	"strconv"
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
	return s.send(to, subject, body, "text/plain")
}

func (s *EmailService) SendHTMLEmail(to, subject, htmlBody string) error {
	return s.send(to, subject, htmlBody, "text/html")
}

func (s *EmailService) send(to, subject, body, contentType string) error {
	// Skip if no config
	if s.cfg.SMTPHost == "" || s.cfg.SMTPPort == "" {
		log.Printf("⚠️ SMTP config missing, logging email instead\nTo: %s | Subject: %s\nBody:\n%s\n----------------------------------------", to, subject, body)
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

	// Compose email headers
	headers := make(map[string]string)
	headers["From"] = fromAddr
	headers["To"] = to
	headers["Subject"] = subject
	headers["MIME-Version"] = "1.0"
	headers["Content-Type"] = fmt.Sprintf("%s; charset=UTF-8", contentType)

	// Build message
	message := ""
	for k, v := range headers {
		message += fmt.Sprintf("%s: %s\r\n", k, v)
	}
	message += "\r\n" + body

	// Using standard smtp.SendMail which handles STARTTLS automatically for port 587
	// For 465 (SSL), we need custom handling, but standard lib often suffices for 587/25

	if port == 465 {
		return s.sendSSL(smtpAddr, auth, fromAddr, []string{to}, []byte(message))
	}

	return smtp.SendMail(smtpAddr, auth, fromAddr, []string{to}, []byte(message))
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
