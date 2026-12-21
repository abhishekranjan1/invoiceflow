package contracttest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeT records failures so we can assert that a bad response is caught.
type fakeT struct {
	testing.TB
	failed bool
	msg    string
}

func (f *fakeT) Helper() {}
func (f *fakeT) Errorf(format string, args ...any) {
	f.failed = true
	f.msg = strings.TrimSpace(format)
}
func (f *fakeT) Fatalf(format string, args ...any) { f.Errorf(format, args...); panic(f) }
func (f *fakeT) Fatal(args ...any)                 { f.failed = true; panic(f) }
func (f *fakeT) Logf(string, ...any)               {}

func check(t *testing.T, req *http.Request, resp *http.Response) (failed bool) {
	t.Helper()
	spec := LoadSpec(t, "testdata/mini.yaml")
	ft := &fakeT{TB: t}
	defer func() {
		if r := recover(); r != nil && r != any(ft) {
			panic(r)
		}
		failed = ft.failed
	}()
	AssertResponse(ft, spec, req, resp)
	return
}

func response(status int, ctype, body string, headers map[string]string) *http.Response {
	rec := httptest.NewRecorder()
	if ctype != "" {
		rec.Header().Set("Content-Type", ctype)
	}
	for k, v := range headers {
		rec.Header().Set(k, v)
	}
	rec.WriteHeader(status)
	_, _ = io.WriteString(rec, body)
	return rec.Result()
}

func get(path string) *http.Request { return httptest.NewRequest(http.MethodGet, path, nil) }

func TestLoadSpecParsesMini(t *testing.T) {
	spec := LoadSpec(t, "testdata/mini.yaml")
	if spec.Paths.Len() != 2 {
		t.Fatalf("paths %d", spec.Paths.Len())
	}
}

func TestValidResponsePasses(t *testing.T) {
	resp := response(200, "application/json", `{"id":"t1","amount_minor":1200,"currency":"GBP"}`, map[string]string{"X-Request-Id": "req_1"})
	if check(t, get("/v1/things/t1"), resp) {
		t.Fatal("valid response was rejected")
	}
}

func TestValidListAndBodyStillReadable(t *testing.T) {
	resp := response(200, "application/json; charset=utf-8", `{"items":[]}`, nil)
	if check(t, get("/v1/things"), resp) {
		t.Fatal("rejected")
	}
	b, _ := io.ReadAll(resp.Body)
	if string(b) != `{"items":[]}` {
		t.Fatalf("body consumed: %q", b)
	}
}

func TestProblemResponsePasses(t *testing.T) {
	resp := response(404, "application/problem+json", `{"type":"x","title":"Not found","status":404,"code":"a.b"}`, nil)
	if check(t, get("/v1/things/zz"), resp) {
		t.Fatal("rejected")
	}
}

func TestBadResponsesFail(t *testing.T) {
	good := `{"id":"t1","amount_minor":1200,"currency":"GBP"}`
	hdr := map[string]string{"X-Request-Id": "req_1"}
	cases := map[string]*http.Response{
		"wrong type":         response(200, "application/json", `{"id":"t1","amount_minor":"12","currency":"GBP"}`, hdr),
		"missing field":      response(200, "application/json", `{"id":"t1"}`, hdr),
		"extra field":        response(200, "application/json", `{"id":"t1","amount_minor":1,"currency":"GBP","x":1}`, hdr),
		"undocumented code":  response(418, "application/json", good, hdr),
		"missing header":     response(200, "application/json", good, nil),
		"text content type":  response(200, "text/plain", good, hdr),
		"no content type":    response(200, "", good, hdr),
		"problem as json ok": nil,
	}
	delete(cases, "problem as json ok")
	for name, resp := range cases {
		if !check(t, get("/v1/things/t1"), resp) {
			t.Errorf("%s: should fail", name)
		}
	}
}

func TestUnknownOperationFails(t *testing.T) {
	if !check(t, get("/v1/nothing"), response(200, "application/json", `{}`, nil)) {
		t.Fatal("unknown path should fail")
	}
}
