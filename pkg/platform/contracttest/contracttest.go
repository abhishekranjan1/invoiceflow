// Package contracttest checks real HTTP responses against an OpenAPI document, so a service
// that drifts from its contract fails its own tests.
package contracttest

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// LoadSpec loads and validates the OpenAPI file at path, failing the test when it is invalid.
func LoadSpec(t testing.TB, path string) *openapi3.T {
	t.Helper()
	loader := openapi3.NewLoader()
	spec, err := loader.LoadFromFile(path)
	if err != nil {
		t.Fatalf("contracttest: load %s: %v", path, err)
	}
	if err := spec.Validate(context.Background()); err != nil {
		t.Fatalf("contracttest: invalid spec %s: %v", path, err)
	}
	return spec
}

// AssertResponse finds the operation that req belongs to and validates resp (status, declared
// headers, content type and JSON body) against it. The response body is left readable.
func AssertResponse(t testing.TB, spec *openapi3.T, req *http.Request, resp *http.Response) {
	t.Helper()
	router, err := legacy.NewRouter(spec)
	if err != nil {
		t.Fatalf("contracttest: router: %v", err)
	}
	route, params, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("contracttest: no operation for %s %s: %v", req.Method, req.URL.Path, err)
		return
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("contracttest: read body: %v", err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if len(body) > 0 && mt != "application/json" && mt != "application/problem+json" {
		t.Errorf("contracttest: content type %q is not application/json or application/problem+json", resp.Header.Get("Content-Type"))
		return
	}

	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: req, PathParams: params, Route: route,
			Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
		},
		Status:  resp.StatusCode,
		Header:  resp.Header,
		Options: &openapi3filter.Options{IncludeResponseStatus: true},
	}
	in.SetBodyBytes(body)
	if err := openapi3filter.ValidateResponse(req.Context(), in); err != nil {
		t.Errorf("contracttest: %s %s -> %d does not match the contract: %v", req.Method, req.URL.Path, resp.StatusCode, err)
		return
	}
	assertHeaders(t, route.Operation, resp)
}

// assertHeaders checks the required headers the spec declares for the response status.
func assertHeaders(t testing.TB, op *openapi3.Operation, resp *http.Response) {
	t.Helper()
	ref := op.Responses.Status(resp.StatusCode)
	if ref == nil {
		ref = op.Responses.Default()
	}
	if ref == nil || ref.Value == nil {
		return
	}
	for name, h := range ref.Value.Headers {
		if h.Value != nil && h.Value.Required && resp.Header.Get(name) == "" {
			t.Errorf("contracttest: response %s is missing required header %s", strconv.Itoa(resp.StatusCode), name)
		}
	}
}
