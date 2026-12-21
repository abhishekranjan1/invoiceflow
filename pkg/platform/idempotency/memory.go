package idempotency

import (
	"context"
	"sync"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

type memKey struct{ tenant, key string }

type memEntry struct {
	rec     Record
	created time.Time
}

// Memory is an in-process Store for tests and single-instance demos.
type Memory struct {
	clk  clock.Clock
	mu   sync.Mutex
	data map[memKey]memEntry
}

// NewMemory returns an empty store that reads time from clk.
func NewMemory(clk clock.Clock) *Memory {
	return &Memory{clk: clk, data: map[memKey]memEntry{}}
}

// Begin implements Store.
func (m *Memory) Begin(_ context.Context, tenant, key, requestHash string, ttl time.Duration) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, now := memKey{tenant, key}, m.clk.Now()
	if e, ok := m.data[k]; ok && now.Sub(e.created) < ttl {
		return e.rec, false, nil
	}
	m.data[k] = memEntry{rec: Record{RequestHash: requestHash}, created: now}
	return Record{}, true, nil
}

// Complete implements Store.
func (m *Memory) Complete(_ context.Context, tenant, key string, resp Response) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memKey{tenant, key}
	e, ok := m.data[k]
	if !ok {
		return errx.NewNotFound("idempotency.not_found", "idempotency key was not started")
	}
	e.rec.Done, e.rec.Response = true, resp
	m.data[k] = e
	return nil
}

// Get implements Store.
func (m *Memory) Get(_ context.Context, tenant, key string) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.data[memKey{tenant, key}]
	return e.rec, ok, nil
}
