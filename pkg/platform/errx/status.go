package errx

import "net/http"

// statusByKind is the single place a kind becomes an HTTP status.
var statusByKind = map[Kind]int{
	KindNotFound: http.StatusNotFound,

	KindInvalid: http.StatusUnprocessableEntity,

	KindConflict: http.StatusConflict,

	KindUnauthenticated: http.StatusUnauthorized,

	KindForbidden: http.StatusForbidden,

	KindUnavailable: http.StatusServiceUnavailable,

	KindInternal: http.StatusInternalServerError,
}

// StatusFor returns the HTTP status for a kind; unknown kinds are 500.
func StatusFor(k Kind) int {
	if s, ok := statusByKind[k]; ok {
		return s
	}
	return http.StatusInternalServerError
}
