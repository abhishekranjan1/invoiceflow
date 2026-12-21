// Package httpapi holds the invoice service's HTTP-facing pieces: wire models, mappers and the
// paging cursor. Handlers and routes live alongside them.
package httpapi

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// CodeInvalidCursor is the stable error code for a cursor the service did not issue.
const CodeInvalidCursor = "request.invalid_cursor"

const cursorSep = "|"

// EncodeCursor makes the opaque cursor for the position after (createdAt, id): base64url, no
// padding, of "<created_at RFC3339Nano UTC>|<id>". Clients must not parse it.
func EncodeCursor(createdAt time.Time, id string) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + cursorSep + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor reverses EncodeCursor. Anything else, including an empty id, is an errx Invalid
// error with code request.invalid_cursor (HTTP 422).
func DecodeCursor(c string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", invalidCursor()
	}
	ts, id, ok := strings.Cut(string(raw), cursorSep)
	if !ok || id == "" {
		return time.Time{}, "", invalidCursor()
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, "", invalidCursor()
	}
	return at.UTC(), id, nil
}

func invalidCursor() error {
	return errx.NewInvalid(CodeInvalidCursor, "the cursor is not valid").WithStatus(422)
}
