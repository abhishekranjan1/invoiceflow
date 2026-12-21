package httpapi

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

func TestCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 8, 7, 123456000, time.UTC)
	c := EncodeCursor(at, "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0X")
	gotAt, gotID, err := DecodeCursor(c)
	if err != nil {
		t.Fatal(err)
	}
	if !gotAt.Equal(at) || gotID != "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0X" {
		t.Fatalf("got %v %q", gotAt, gotID)
	}
}

func TestCursorIsOpaqueBase64URL(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	c := EncodeCursor(at, "inv_1")
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		t.Fatalf("not unpadded base64url: %v", err)
	}
	if string(raw) != "2026-01-02T03:04:05Z|inv_1" {
		t.Fatalf("payload %q", raw)
	}
}

func TestCursorNonUTCInputIsNormalised(t *testing.T) {
	zone := time.FixedZone("x", 3600)
	at := time.Date(2026, 1, 2, 4, 4, 5, 0, zone)
	gotAt, _, err := DecodeCursor(EncodeCursor(at, "inv_1"))
	if err != nil || !gotAt.Equal(at) {
		t.Fatalf("got %v %v", gotAt, err)
	}
}

func TestDecodeCursorRejects(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	cases := map[string]string{
		"empty":         "",
		"not base64":    "!!!not base64!!!",
		"no separator":  enc("2026-01-02T03:04:05Z"),
		"empty id":      enc("2026-01-02T03:04:05Z|"),
		"bad time":      enc("yesterday|inv_1"),
		"empty time":    enc("|inv_1"),
		"padded base64": base64.URLEncoding.EncodeToString([]byte("2026-01-02T03:04:05Z|i")),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := DecodeCursor(c)
			ae, ok := errx.As(err)
			if !ok {
				t.Fatalf("want errx, got %v", err)
			}
			if ae.Code != "request.invalid_cursor" || ae.Kind != errx.KindInvalid || ae.Status() != 422 {
				t.Fatalf("got code %q kind %v status %d", ae.Code, ae.Kind, ae.Status())
			}
		})
	}
}
