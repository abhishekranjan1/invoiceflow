// Package health serves the liveness, readiness and startup endpoints.
package health

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// CheckTimeout bounds every single check so one stuck dependency cannot hang a probe.
const CheckTimeout = time.Second

// Checker is one dependency that can be probed, such as the database or the broker.
type Checker interface {
	// Name is the key shown in the response.
	Name() string
	// Check returns nil when the dependency is usable.
	Check(ctx context.Context) error
}

// Kind selects which probe a handler answers.
type Kind string

// The three probes.
const (
	Live    Kind = "live"
	Ready   Kind = "ready"
	Startup Kind = "startup"
)

type response struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// Handler answers one probe as {"status","checks"}. Live is always 200 while the process
// runs and runs no checks; Ready and Startup run every checker (1 second each, in parallel)
// and answer 503 when any fails. Failure text is never put in the body.
func Handler(kind Kind, checkers ...Checker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := response{Status: "ok", Checks: map[string]string{}}
		code := http.StatusOK
		if kind != Live {
			var mu sync.Mutex
			var wg sync.WaitGroup
			for _, c := range checkers {
				wg.Add(1)
				go func(c Checker) {
					defer wg.Done()
					ctx, cancel := context.WithTimeout(r.Context(), CheckTimeout)
					defer cancel()
					res := "ok"
					if err := c.Check(ctx); err != nil {
						res = "fail"
					}
					mu.Lock()
					resp.Checks[c.Name()] = res
					mu.Unlock()
				}(c)
			}
			wg.Wait()
			for _, res := range resp.Checks {
				if res != "ok" {
					resp.Status = "fail"
					code = http.StatusServiceUnavailable
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(resp)
	})
}

// Mount registers /livez, /readyz and /startupz on mux; ready and startup are the checkers
// for the readiness and startup probes.
func Mount(mux *http.ServeMux, ready, startup []Checker) {
	mux.Handle("/livez", Handler(Live))
	mux.Handle("/readyz", Handler(Ready, ready...))
	mux.Handle("/startupz", Handler(Startup, startup...))
}
