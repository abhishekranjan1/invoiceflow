package httpclient

import (
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
)

// retryableStatus lists the only answers worth a second try (design 8.8); other 4xx never are.
func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// isProblem reports whether the response carries an RFC 9457 document.
func isProblem(h http.Header) bool {
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err == nil && mt == "application/problem+json"
}

// kindForStatus is the one place a downstream status becomes a Kind.
func kindForStatus(code int) errx.Kind {
	switch {
	case code == http.StatusNotFound:
		return errx.KindNotFound
	case code == http.StatusConflict, code == http.StatusPreconditionFailed:
		return errx.KindConflict
	case code == http.StatusUnauthorized:
		return errx.KindUnauthenticated
	case code == http.StatusForbidden:
		return errx.KindForbidden
	case code == http.StatusTooManyRequests, code >= 500 && code != http.StatusInternalServerError:
		return errx.KindUnavailable
	case code >= 500:
		return errx.KindInternal
	default: // 400, 422 and any other 4xx are the caller's mistake
		return errx.KindInvalid
	}
}

// parseRetryAfter reads delta-seconds or an HTTP date; ok is false when absent or invalid.
func parseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d, true
		}
		return 0, true
	}
	return 0, false
}

// errorFromResponse turns a non-2xx answer into an *errx.AppError. A problem document supplies
// the code and message; any other body is ignored so another service's internals never leak.
func errorFromResponse(status int, h http.Header, body []byte) error {
	kind := kindForStatus(status)
	code := "downstream.http_" + strconv.Itoa(status)
	msg := http.StatusText(status)
	var details []errx.FieldError
	var detail string
	if isProblem(h) {
		var p errx.Problem // unknown fields are tolerated: another service may add some
		if json.Unmarshal(body, &p) == nil {
			if p.Code != "" {
				code = p.Code
			}
			if p.Title != "" {
				msg = p.Title
			} else if p.Detail != "" {
				msg = p.Detail
			}
			detail, details = p.Detail, p.Errors
		}
	}
	if msg == "" {
		msg = "Downstream error"
	}
	ae := &errx.AppError{Code: code, Kind: kind, Message: msg, Details: details}
	if detail != "" {
		ae = ae.WithDetail(detail)
	}
	ae = ae.WithStatus(status).WithRetryable(retryableStatus(status))
	var err error = ae
	if ae.Retryable {
		if d, ok := parseRetryAfter(h.Get("Retry-After"), time.Now()); ok {
			err = resilience.WithRetryAfter(ae, d)
		}
	}
	return err
}
