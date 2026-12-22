package httpapi

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

const reminderCursorSep = "|"

// encodeReminderCursor makes the opaque cursor for the position after (dueAt, id), the last item
// of a page: base64url, no padding, of "<due_at RFC3339Nano UTC>|<id>". Clients must not parse it.
func encodeReminderCursor(dueAt time.Time, id string) string {
	raw := dueAt.UTC().Format(time.RFC3339Nano) + reminderCursorSep + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// parseReminderCursor reverses encodeReminderCursor; absent means from the start. Anything the
// service did not issue is request.invalid_cursor (400), like the plan list.
func parseReminderCursor(s string) (ports.Keyset, error) {
	if s == "" {
		return ports.Keyset{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		if ts, id, ok := strings.Cut(string(raw), reminderCursorSep); ok && id != "" {
			if at, perr := time.Parse(time.RFC3339Nano, ts); perr == nil {
				return ports.Keyset{BeforeDueAt: at.UTC(), BeforeID: id}, nil
			}
		}
	}
	return ports.Keyset{}, badRequest("request.invalid_cursor", "cursor is not valid")
}
