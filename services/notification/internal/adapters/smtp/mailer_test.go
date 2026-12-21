package smtp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/domain"
)

type received struct {
	from, to string
	data     string
}

// fakeServer is a minimal SMTP server. dataReplies is consumed one entry per DATA end
// (default "250 ok"), so a test can script "451" then "250".
type fakeServer struct {
	ln          net.Listener
	mu          sync.Mutex
	dataReplies []string
	attempts    int
	got         []received
}

func newFakeServer(t *testing.T, dataReplies ...string) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{ln: ln, dataReplies: dataReplies}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *fakeServer) addr() string { return s.ln.Addr().String() }

func (s *fakeServer) nextReply() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	if len(s.dataReplies) == 0 {
		return "250 ok"
	}
	r := s.dataReplies[0]
	s.dataReplies = s.dataReplies[1:]
	return r
}

func (s *fakeServer) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(l string) { _, _ = io.WriteString(c, l+"\r\n") }
	say("220 fake ESMTP")
	var cur received
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250 fake")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			cur.from = strings.Trim(strings.TrimSpace(line[len("MAIL FROM:"):]), "<>")
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			cur.to = strings.Trim(strings.TrimSpace(line[len("RCPT TO:"):]), "<>")
			say("250 ok")
		case cmd == "DATA":
			say("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, ".")) // undo dot-stuffing
			}
			cur.data = b.String()
			reply := s.nextReply()
			if strings.HasPrefix(reply, "250") {
				s.mu.Lock()
				s.got = append(s.got, cur)
				s.mu.Unlock()
			}
			say(reply)
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func fastPolicy(attempts int) resilience.Policy {
	return resilience.Policy{
		MaxAttempts: attempts, Base: time.Millisecond, Max: time.Millisecond,
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
}

var testMsg = domain.Message{
	Subject: "Friendly reminder: invoice INV-1 is overdue\r\nBcc: evil@example.com",
	Text:    "Hello Ada,\nplease pay USD 1,250.00.\n.\nthanks",
	HTML:    "<p>Hello Ada</p><p>please pay <b>USD 1,250.00</b></p>",
}

func TestSendDeliversMultipartAlternative(t *testing.T) {
	srv := newFakeServer(t)
	m, err := NewMailer(srv.addr(), "InvoiceFlow <billing@invoiceflow.test>", WithPolicy(fastPolicy(3)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), testMsg, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(srv.got) != 1 {
		t.Fatalf("messages received: %d", len(srv.got))
	}
	r := srv.got[0]
	if r.from != "billing@invoiceflow.test" || r.to != "ada@example.com" {
		t.Fatalf("envelope %+v", r)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(r.data))
	if err != nil {
		t.Fatal(err)
	}
	h := parsed.Header
	if h.Get("From") == "" || h.Get("To") != "<ada@example.com>" || h.Get("Date") == "" || !strings.HasPrefix(h.Get("Message-Id"), "<") {
		t.Fatalf("headers %v", h)
	}
	if !strings.HasSuffix(h.Get("Message-Id"), "@invoiceflow.test>") {
		t.Fatalf("message id %q", h.Get("Message-Id"))
	}
	if h.Get("Bcc") != "" {
		t.Fatal("subject injected a header")
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if err != nil || subj != "Friendly reminder: invoice INV-1 is overdue"+"Bcc: evil@example.com" {
		t.Fatalf("subject %q %v", subj, err)
	}
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q %v", mt, err)
	}
	mr := multipart.NewReader(parsed.Body, params["boundary"])
	var types, bodies []string
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(p))
		types = append(types, p.Header.Get("Content-Type"))
		bodies = append(bodies, strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	if len(types) != 2 || !strings.HasPrefix(types[0], "text/plain") || !strings.HasPrefix(types[1], "text/html") {
		t.Fatalf("parts %v", types)
	}
	if bodies[0] != testMsg.Text || bodies[1] != testMsg.HTML {
		t.Fatalf("bodies %q", bodies)
	}
}

func TestSendRetriesTemporaryAnswer(t *testing.T) {
	srv := newFakeServer(t, "451 try again later", "250 ok")
	m, _ := NewMailer(srv.addr(), "billing@invoiceflow.test", WithPolicy(fastPolicy(3)))
	if err := m.Send(context.Background(), testMsg, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if srv.attempts != 2 || len(srv.got) != 1 {
		t.Fatalf("attempts %d, delivered %d", srv.attempts, len(srv.got))
	}
}

func TestSendGivesUpOnTemporaryAnswerAsRetryable(t *testing.T) {
	srv := newFakeServer(t, "451 no", "451 no", "451 no", "451 no")
	m, _ := NewMailer(srv.addr(), "billing@invoiceflow.test", WithPolicy(fastPolicy(3)))
	err := m.Send(context.Background(), testMsg, "ada@example.com")
	if err == nil || !errx.IsRetryable(err) {
		t.Fatalf("want a retryable error, got %v", err)
	}
	if srv.attempts != 3 {
		t.Fatalf("attempts %d", srv.attempts)
	}
}

func TestSendPermanentAnswerIsNotRetried(t *testing.T) {
	srv := newFakeServer(t, "550 no such mailbox", "250 ok")
	m, _ := NewMailer(srv.addr(), "billing@invoiceflow.test", WithPolicy(fastPolicy(3)))
	err := m.Send(context.Background(), testMsg, "ada@example.com")
	ae, ok := errx.As(err)
	if !ok || errx.IsRetryable(err) || ae.Code != CodePermanent {
		t.Fatalf("want a permanent errx error, got %v", err)
	}
	if srv.attempts != 1 {
		t.Fatalf("attempts %d", srv.attempts)
	}
}

func TestSendNetworkErrorIsRetriedAndRetryable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens any more
	tries := 0
	p := fastPolicy(3)
	p.OnRetry = func(int, error, time.Duration) { tries++ }
	m, _ := NewMailer(addr, "billing@invoiceflow.test", WithPolicy(p))
	err = m.Send(context.Background(), testMsg, "ada@example.com")
	if err == nil || !errx.IsRetryable(err) || tries != 2 {
		t.Fatalf("err %v, retries %d", err, tries)
	}
}

func TestSendRejectsBadRecipient(t *testing.T) {
	m, _ := NewMailer("127.0.0.1:1", "billing@invoiceflow.test")
	for _, to := range []string{"", "not-an-address", "a@example.com\r\nBcc: b@example.com"} {
		if err := m.Send(context.Background(), testMsg, to); err == nil || errx.IsRetryable(err) {
			t.Fatalf("%q: got %v", to, err)
		}
	}
}

func TestNewMailerValidates(t *testing.T) {
	if _, err := NewMailer("nohostport", "a@b.test"); err == nil {
		t.Fatal("bad addr accepted")
	}
	if _, err := NewMailer("h:25", "nope"); err == nil {
		t.Fatal("bad from accepted")
	}
}

func TestSendLogsOnlyMaskedRecipient(t *testing.T) {
	srv := newFakeServer(t)
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	m, _ := NewMailer(srv.addr(), "billing@invoiceflow.test", WithLogger(log))
	if err := m.Send(context.Background(), testMsg, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "ada@example.com") || !strings.Contains(buf.String(), "a***@example.com") {
		t.Fatalf("log %q", buf.String())
	}
}
