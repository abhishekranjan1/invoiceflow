package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// messagesPath is the mail catcher's list and delete endpoint.
const messagesPath = "/api/v1/messages"

// Message is one mail in the catcher, reduced to what the scenarios assert on.
type Message struct {
	ID      string
	Subject string
	To      []string
}

// About reports whether the subject names the invoice number. The reminder templates put the
// number in every subject.
func (m Message) About(number string) bool { return strings.Contains(m.Subject, number) }

// ParseMessages reads the mail catcher's list answer.
func ParseMessages(r io.Reader) ([]Message, error) {
	var doc struct {
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
			To      []struct {
				Address string `json:"Address"`
			} `json:"To"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("harness: read mail list: %w", err)
	}
	out := make([]Message, 0, len(doc.Messages))
	for _, m := range doc.Messages {
		msg := Message{ID: m.ID, Subject: m.Subject}
		for _, t := range m.To {
			msg.To = append(msg.To, t.Address)
		}
		out = append(out, msg)
	}
	return out, nil
}

// Mail lists the messages the mail catcher holds.
func (h *Harness) Mail(ctx context.Context) ([]Message, error) {
	resp, err := h.send(ctx, http.MethodGet, h.stack.MailURL+messagesPath, nil, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return nil, err
	}
	return ParseMessages(resp.Body)
}

// ClearMail deletes every message in the mail catcher.
func (h *Harness) ClearMail(ctx context.Context) error {
	resp, err := h.send(ctx, http.MethodDelete, h.stack.MailURL+messagesPath, nil, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return statusError(resp)
}

// WaitForMail polls until the catcher holds at least want messages and the count then stays the
// same for Settle, so a mail that should not exist has a moment to show up. Reminders travel
// through the broker, so a run's mail arrives a little after the run answers.
func (h *Harness) WaitForMail(ctx context.Context, want int, timeout time.Duration) ([]Message, error) {
	deadline := time.Now().Add(timeout)
	for {
		msgs, err := h.Mail(ctx)
		if err != nil {
			return nil, err
		}
		if len(msgs) >= want {
			if err := sleep(ctx, h.Settle); err != nil {
				return nil, err
			}
			again, err := h.Mail(ctx)
			if err != nil {
				return nil, err
			}
			if len(again) == len(msgs) {
				return again, nil
			}
		}
		if time.Now().After(deadline) {
			return msgs, fmt.Errorf("harness: waited %s for %d mails, the catcher holds %d", timeout, want, len(msgs))
		}
		if err := sleep(ctx, h.Poll); err != nil {
			return nil, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// CountAbout counts the messages whose subject names the invoice number.
func CountAbout(msgs []Message, number string) int {
	n := 0
	for _, m := range msgs {
		if m.About(number) {
			n++
		}
	}
	return n
}

// SentTo reports whether the message went to the address.
func (m Message) SentTo(addr string) bool {
	for _, t := range m.To {
		if strings.EqualFold(t, addr) {
			return true
		}
	}
	return false
}

// mailTimeout bounds how long a scenario waits for a run's mail to reach the catcher.
const mailTimeout = 30 * time.Second

// RunRemindersAndWait starts a run and waits until the catcher holds the mails the run said it
// allowed on top of the already messages held before it. It returns the run result and every
// message then held.
func (h *Harness) RunRemindersAndWait(ctx context.Context, already int) (RunResult, []Message, error) {
	res, err := h.RunReminders(ctx)
	if err != nil {
		return res, nil, err
	}
	msgs, err := h.WaitForMail(ctx, already+res.Allowed, mailTimeout)
	return res, msgs, err
}
