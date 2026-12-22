// Package auth checks bearer tokens against the identity provider's keys and turns the token
// into the principal that the services trust (design 7.5 and 8.9).
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// ErrUnknownKey means the token names a key id the provider does not publish.
var ErrUnknownKey = errors.New("auth: unknown signing key")

const maxJWKSBytes = 1 << 20

// KeySet is a cached JWKS. It refreshes on a timer (Run) and when a token names an unknown key
// id, but never more often than minRefresh, so a flood of bad tokens cannot hammer the provider.
type KeySet struct {
	url        string
	hc         *http.Client
	clk        clock.Clock
	minRefresh time.Duration

	fetchMu     sync.Mutex // one fetch at a time
	mu          sync.RWMutex
	keys        jose.JSONWebKeySet
	loaded      bool
	lastAttempt time.Time
}

// NewKeySet builds a KeySet that fetches url with hc.
func NewKeySet(url string, hc *http.Client, clk clock.Clock, minRefresh time.Duration) *KeySet {
	return &KeySet{url: url, hc: hc, clk: clk, minRefresh: minRefresh}
}

// Refresh fetches the key set now and replaces the cache on success.
func (k *KeySet) Refresh(ctx context.Context) error {
	k.fetchMu.Lock()
	defer k.fetchMu.Unlock()
	return k.fetch(ctx)
}

func (k *KeySet) fetch(ctx context.Context) error {
	k.mu.Lock()
	k.lastAttempt = k.clk.Now()
	k.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return err
	}
	resp, err := k.hc.Do(req)
	if err != nil {
		return fmt.Errorf("fetch keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch keys: status %d", resp.StatusCode)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJWKSBytes)).Decode(&set); err != nil {
		return fmt.Errorf("fetch keys: decode: %w", err)
	}
	if len(set.Keys) == 0 {
		return errors.New("fetch keys: the key set is empty")
	}
	k.mu.Lock()
	k.keys, k.loaded = set, true
	k.mu.Unlock()
	return nil
}

func (k *KeySet) lookup(kid string) (*jose.JSONWebKey, bool, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if ks := k.keys.Key(kid); len(ks) > 0 {
		return &ks[0], true, k.loaded
	}
	return nil, false, k.loaded
}

// Key returns the key with id kid. An unknown kid triggers one rate-limited refresh. When keys
// have never been loaded the error is Unavailable (503), not a token problem.
func (k *KeySet) Key(ctx context.Context, kid string) (*jose.JSONWebKey, error) {
	if key, ok, _ := k.lookup(kid); ok {
		return key, nil
	}
	k.fetchMu.Lock()
	k.mu.RLock()
	due := k.clk.Now().Sub(k.lastAttempt) >= k.minRefresh
	k.mu.RUnlock()
	var ferr error
	if due {
		ferr = k.fetch(ctx)
		if ferr != nil {
			slog.WarnContext(ctx, "key refresh failed", "error", ferr)
		}
	}
	k.fetchMu.Unlock()

	key, ok, loaded := k.lookup(kid)
	switch {
	case ok:
		return key, nil
	case !loaded:
		return nil, errx.NewUnavailable("auth.keys_unavailable", "Sign-in keys are not available yet").WithCause(ferr)
	}
	return nil, ErrUnknownKey
}

// Run loads the keys, retrying every retry until the first load works (the provider may start
// after the gateway), then refreshes every interval until ctx ends.
func (k *KeySet) Run(ctx context.Context, interval, retry time.Duration) {
	for {
		err := k.Refresh(ctx)
		if err == nil {
			break
		}
		slog.WarnContext(ctx, "waiting for the identity provider keys", "error", err)
		if !sleep(ctx, retry) {
			return
		}
	}
	for sleep(ctx, interval) {
		if err := k.Refresh(ctx); err != nil {
			slog.WarnContext(ctx, "key refresh failed; keeping the cached keys", "error", err)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
