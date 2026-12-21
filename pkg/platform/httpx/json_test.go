package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

type in struct {
	Name string `json:"name"`
}

func post(body, ctype string) (*httptest.ResponseRecorder, *http.Request) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	return httptest.NewRecorder(), r
}

func TestDecodeJSON(t *testing.T) {
	cases := []struct {
		name, body, ctype, code string
		status                  int
		max                     int64
	}{
		{"ok", `{"name":"a"}`, "application/json", "", 0, 1024},
		{"ok with charset and newline", "{\"name\":\"a\"}\n", "application/json; charset=utf-8", "", 0, 1024},
		{"no content type", `{}`, "", "request.unsupported_media_type", 415, 1024},
		{"wrong content type", `{}`, "text/plain", "request.unsupported_media_type", 415, 1024},
		{"too large", `{"name":"aaaaaaaaaaaaaaaaaaaa"}`, "application/json", "request.too_large", 413, 10},
		{"unknown field", `{"nope":1}`, "application/json", "request.unknown_field", 400, 1024},
		{"trailing data", `{"name":"a"} {}`, "application/json", "request.trailing_data", 400, 1024},
		{"trailing garbage", `{"name":"a"}x`, "application/json", "request.trailing_data", 400, 1024},
		{"malformed", `{"name":`, "application/json", "request.invalid_json", 400, 1024},
		{"empty", ``, "application/json", "request.invalid_json", 400, 1024},
		{"wrong type", `{"name":5}`, "application/json", "request.invalid_json", 400, 1024},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, r := post(c.body, c.ctype)
			var dst in
			err := DecodeJSON(w, r, &dst, c.max)
			if c.code == "" {
				if err != nil || dst.Name != "a" {
					t.Fatalf("err=%v dst=%+v", err, dst)
				}
				return
			}
			ae, ok := errx.As(err)
			if !ok || ae.Code != c.code || ae.Status() != c.status {
				t.Fatalf("got %v, want %s/%d", err, c.code, c.status)
			}
		})
	}
}

func TestDecodeJSONDefaultLimit(t *testing.T) {
	w, r := post(`{"name":"`+strings.Repeat("a", int(DefaultMaxBytes))+`"}`, "application/json")
	var dst in
	if ae, _ := errx.As(DecodeJSON(w, r, &dst, 0)); ae == nil || ae.Code != "request.too_large" {
		t.Fatalf("zero maxBytes must use DefaultMaxBytes, got %v", ae)
	}
}

func TestWriteJSON(t *testing.T) {
	w := httptest.NewRecorder()
	if err := WriteJSON(w, http.StatusCreated, in{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if w.Code != 201 || w.Header().Get("Content-Type") != "application/json" || strings.TrimSpace(w.Body.String()) != `{"name":"a"}` {
		t.Fatalf("%d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}

func TestNonNil(t *testing.T) {
	var s []int
	w := httptest.NewRecorder()
	_ = WriteJSON(w, 200, map[string]any{"items": NonNil(s)})
	if strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Fatal(w.Body.String())
	}
	if got := NonNil([]int{1}); len(got) != 1 {
		t.Fatal(got)
	}
}
