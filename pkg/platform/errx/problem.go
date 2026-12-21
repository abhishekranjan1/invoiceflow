package errx

import "net/http"

// TypeBaseURL prefixes the problem "type" URI; services may override it at start-up.
var TypeBaseURL = "https://docs.invoiceflow.example/errors/"

// CodeInternal is the code of the generic problem for unexpected errors.
const CodeInternal = "internal.error"

// Problem is the RFC 9457 problem document (application/problem+json).
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Code      string       `json:"code"`
	Detail    string       `json:"detail,omitempty"`
	Instance  string       `json:"instance,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	TraceID   string       `json:"trace_id,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
}

// ToProblem turns any error into a problem document. Errors that are not AppErrors (and
// nil) become a generic 500 with no cause text, so internals never reach a client.
func ToProblem(err error, requestID, traceID, instance string) Problem {
	p := Problem{RequestID: requestID, TraceID: traceID, Instance: instance}
	ae, ok := As(err)
	if !ok {
		p.Type = TypeBaseURL + CodeInternal
		p.Title = "Internal error"
		p.Status = http.StatusInternalServerError
		p.Code = CodeInternal
		return p
	}
	p.Type = TypeBaseURL + ae.Code
	p.Title = ae.Message
	p.Status = ae.Status()
	p.Code = ae.Code
	p.Detail = ae.detail
	p.Errors = ae.Details
	return p
}
