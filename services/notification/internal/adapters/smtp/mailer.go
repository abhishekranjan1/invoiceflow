// Package smtp sends rendered reminder messages over SMTP. It talks plain SMTP without
// authentication or TLS: it is meant for the mail catcher used locally and for a relay on a
// trusted network.
package smtp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	netsmtp "net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

// Timeout bounds the dial and every write to the server.
const Timeout = 5 * time.Second

// Error codes of the errors Send returns.
const (
	CodeTemporary = "notification.smtp_temporary" // 4xx answer or network error, retryable
	CodePermanent = "notification.smtp_rejected"  // 5xx answer, not retryable
	CodeBadInput  = "notification.mail_invalid"   // bad address, not retryable
)

// Mailer implements ports.Mailer over SMTP.
type Mailer struct {
	addr   string
	from   *mail.Address
	policy resilience.Policy
	clock  clock.Clock
	log    *slog.Logger
}

var _ ports.Mailer = (*Mailer)(nil)

// Option tunes a Mailer.
type Option func(*Mailer)

// WithPolicy replaces the retry policy (tests use it to avoid waiting).
func WithPolicy(p resilience.Policy) Option { return func(m *Mailer) { m.policy = p } }

// WithClock sets the clock used for the Date header.
func WithClock(c clock.Clock) Option { return func(m *Mailer) { m.clock = c } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(m *Mailer) { m.log = l } }

// NewMailer returns a Mailer that sends through the server at addr (host:port) as from.
func NewMailer(addr, from string, opts ...Option) (*Mailer, error) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return nil, fmt.Errorf("smtp address %q: %w", addr, err)
	}
	f, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("smtp from address %q: %w", from, err)
	}
	m := &Mailer{addr: addr, from: f, policy: resilience.DefaultPolicy(), clock: clock.System{}, log: slog.Default()}
	for _, o := range opts {
		o(m)
	}
	return m, nil
}

// Send mails msg to one address. Temporary answers (4xx) and network errors are retried with
// resilience.Retry; a permanent answer (5xx) comes back at once as a non-retryable errx error.
func (m *Mailer) Send(ctx context.Context, msg domain.Message, to string) error {
	rcpt, err := mail.ParseAddress(to)
	if err != nil || strings.ContainsAny(to, "\r\n") {
		return errx.NewInvalid(CodeBadInput, "recipient address is not valid")
	}
	body, err := m.build(msg, rcpt)
	if err != nil {
		return errx.NewInternal(CodeBadInput, "message could not be built", err)
	}
	err = resilience.Retry(ctx, m.policy, func(ctx context.Context) error {
		return m.deliver(ctx, rcpt.Address, body)
	})
	if err != nil {
		return err
	}
	m.log.InfoContext(ctx, "mail sent", "to", logx.MaskEmail(rcpt.Address))
	return nil
}

// build returns the full message: headers plus a multipart/alternative body.
func (m *Mailer) build(msg domain.Message, to *mail.Address) ([]byte, error) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	// Header values never carry CR or LF, so a subject cannot inject headers.
	subject := strings.NewReplacer("\r", "", "\n", "").Replace(msg.Subject)
	head := "From: " + m.from.String() + "\r\n" +
		"To: " + to.String() + "\r\n" +
		"Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n" +
		"Date: " + m.clock.Now().UTC().Format(time.RFC1123Z) + "\r\n" +
		"Message-Id: <" + ulid.Make().String() + "@" + m.domain() + ">\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=" + mw.Boundary() + "\r\n\r\n"
	// Plain text first, HTML last: clients prefer the last part they can show.
	for _, p := range []struct{ ctype, body string }{
		{"text/plain; charset=utf-8", msg.Text},
		{"text/html; charset=utf-8", msg.HTML},
	} {
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.ctype},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qw := quotedprintable.NewWriter(pw)
		if _, err := qw.Write([]byte(p.body)); err != nil {
			return nil, err
		}
		if err := qw.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return append([]byte(head), b.Bytes()...), nil
}

// domain is the part after @ of the From address, used in Message-Id.
func (m *Mailer) domain() string {
	if at := strings.LastIndex(m.from.Address, "@"); at >= 0 {
		return m.from.Address[at+1:]
	}
	return "localhost"
}

// deliver runs one SMTP dialogue and classifies its failure.
func (m *Mailer) deliver(ctx context.Context, to string, body []byte) error {
	d := net.Dialer{Timeout: Timeout}
	raw, err := d.DialContext(ctx, "tcp", m.addr)
	if err != nil {
		return classify(err)
	}
	conn := &deadlineConn{Conn: raw}
	host, _, _ := net.SplitHostPort(m.addr)
	c, err := netsmtp.NewClient(conn, host)
	if err != nil {
		_ = raw.Close()
		return classify(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Mail(m.from.Address); err != nil {
		return classify(err)
	}
	if err := c.Rcpt(to); err != nil {
		return classify(err)
	}
	w, err := c.Data()
	if err != nil {
		return classify(err)
	}
	if _, err := w.Write(body); err != nil {
		return classify(err)
	}
	if err := w.Close(); err != nil {
		return classify(err)
	}
	_ = c.Quit()
	return nil
}

// classify maps an SMTP or network error to a retryable or permanent errx error.
func classify(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && (te.Code < 400 || te.Code >= 500) {
		return errx.NewInternal(CodePermanent, fmt.Sprintf("mail server refused the message (%d)", te.Code), err)
	}
	return errx.NewUnavailable(CodeTemporary, "mail server did not accept the message now").WithCause(err)
}

// deadlineConn gives every read and write its own Timeout, so a stalled server cannot hold
// the handler.
type deadlineConn struct{ net.Conn }

func (c *deadlineConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(time.Now().Add(Timeout))
	return c.Conn.Write(p)
}

func (c *deadlineConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(Timeout))
	return c.Conn.Read(p)
}
