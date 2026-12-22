package httpapi

import (
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	when := time.Date(2026, 12, 20, 9, 0, 0, 123456789, time.FixedZone("x", 3600))
	gotAt, gotID, err := DecodeCursor(EncodeCursor(when, "dsp_1"))
	if err != nil || !gotAt.Equal(when) || gotAt.Location() != time.UTC || gotID != "dsp_1" {
		t.Fatalf("round trip = %v %q %v", gotAt, gotID, err)
	}
}

func TestCursorRejectsGarbage(t *testing.T) {
	for _, c := range []string{"!!!", "bm8tc2VwYXJhdG9y", EncodeCursor(time.Now(), ""), "MjAyNi0xMi0yMHxkc3BfMQ"} {
		if _, _, err := DecodeCursor(c); err == nil {
			t.Errorf("cursor %q accepted", c)
		}
	}
}
