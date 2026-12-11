// Package mail sends plain-text email over SMTP with STARTTLS.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/bpfel/passcard/internal/config"
	"github.com/bpfel/passcard/internal/store"
)

// Message is one email.
type Message struct {
	To, Subject, Body string
	ReplyTo           string
}

// Sender sends email.
type Sender interface {
	Send(ctx context.Context, m Message) error
	Enabled() bool
}

// New returns an SMTP sender, a logging sender in development, or a
// disabled sender.
func New(cfg *config.Config, log *slog.Logger) Sender {
	if cfg.SMTP.Enabled() {
		return &smtpSender{cfg: cfg.SMTP, host: cfg.BaseURL.Hostname()}
	}
	if cfg.Dev {
		return &LogSender{Log: log}
	}
	return disabled{}
}

// ErrDisabled is returned when no mail server is configured.
var ErrDisabled = errors.New("mail is not configured")

type disabled struct{}

func (disabled) Send(context.Context, Message) error { return ErrDisabled }
func (disabled) Enabled() bool                       { return false }

// LogSender writes mail to the log (development) and remembers it (tests).
type LogSender struct {
	Log  *slog.Logger
	Sent []Message
}

// Send logs the message.
func (l *LogSender) Send(_ context.Context, m Message) error {
	l.Sent = append(l.Sent, m)
	if l.Log != nil {
		l.Log.Info("mail (development: not sent)", "to", m.To, "subject", m.Subject, "body", m.Body)
	}
	return nil
}

// Enabled is true: development mail "works".
func (l *LogSender) Enabled() bool { return true }

type smtpSender struct {
	cfg  config.SMTP
	host string
}

func (s *smtpSender) Enabled() bool { return true }

// clean strips anything that could inject headers.
func clean(v string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(v))
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	to := clean(m.To)
	if !strings.Contains(to, "@") {
		return fmt.Errorf("bad recipient %q", to)
	}
	var b bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	h("From", clean(s.cfg.From))
	h("To", to)
	if m.ReplyTo != "" {
		h("Reply-To", clean(m.ReplyTo))
	}
	h("Subject", mime.QEncoding.Encode("utf-8", clean(m.Subject)))
	h("Date", time.Now().Format(time.RFC1123Z))
	h("Message-ID", "<"+store.Token(16)+"@"+s.host+">")
	h("MIME-Version", "1.0")
	h("Content-Type", "text/plain; charset=utf-8")
	h("Content-Transfer-Encoding", "quoted-printable")
	h("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(m.Body, "\n", "\r\n")))
	_ = qp.Close()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.Host, s.cfg.Port))
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
		return fmt.Errorf("starttls: %w", err)
	}
	if s.cfg.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Pass, s.cfg.Host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	from := s.cfg.From
	if i := strings.LastIndex(from, "<"); i >= 0 {
		from = strings.TrimSuffix(from[i+1:], ">")
	}
	if err := c.Mail(clean(from)); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(b.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
