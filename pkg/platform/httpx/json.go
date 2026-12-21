package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// DefaultMaxBytes is the request body cap used when a caller passes a limit of zero or less.
const DefaultMaxBytes int64 = 1 << 20

// DecodeJSON reads exactly one JSON value from the request body into dst. It requires
// application/json, caps the body at maxBytes (DefaultMaxBytes when <= 0), and rejects unknown
// fields and any data after the value. Failures are errx errors with 415, 413 or 400 statuses.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return errx.NewInvalid("request.unsupported_media_type", "Content-Type must be application/json").WithStatus(http.StatusUnsupportedMediaType)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return jsonError(err)
	}
	// A second read must hit the end of the body; anything else is trailing data.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return jsonError(err)
		}
		return errx.NewInvalid("request.trailing_data", "Request body must contain a single JSON value").WithStatus(http.StatusBadRequest)
	}
	return nil
}

func jsonError(err error) error {
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		return errx.NewInvalid("request.too_large", "Request body is too large").WithStatus(http.StatusRequestEntityTooLarge).WithCause(err)
	case strings.HasPrefix(err.Error(), "json: unknown field"):
		return errx.NewInvalid("request.unknown_field", "Request body has a field that is not allowed").WithStatus(http.StatusBadRequest).WithCause(err)
	default:
		return errx.NewInvalid("request.invalid_json", "Request body is not valid JSON for this endpoint").WithStatus(http.StatusBadRequest).WithCause(err)
	}
}

// WriteJSON writes v as JSON with the given status and the application/json content type.
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err = w.Write(append(b, '\n'))
	return err
}

// NonNil returns s, or an empty slice when s is nil, so it encodes as [] and never null.
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
