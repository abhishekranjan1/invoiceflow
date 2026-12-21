package outbox

import (
	"context"
	"sort"
	"sync"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Memory is an in-memory Store for unit tests.
type Memory struct {
	mu     sync.Mutex
	nextID int64
	rows   []*memRow
}

type memRow struct {
	Row
	published bool
}

var (
	_ Store          = (*Memory)(nil)
	_ PendingCounter = (*Memory)(nil)
)

// NewMemory returns an empty store.
func NewMemory() *Memory { return &Memory{} }

// Insert implements Store.
func (m *Memory) Insert(_ context.Context, subject string, env eventbus.Envelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	env.Data = append([]byte(nil), env.Data...)
	m.rows = append(m.rows, &memRow{Row: Row{ID: m.nextID, Subject: subject, Envelope: env}})
	return nil
}

// LockPending implements Store.
func (m *Memory) LockPending(_ context.Context, limit int) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var pending []Row
	for _, r := range m.rows {
		if !r.published {
			pending = append(pending, r.Row)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].ID < pending[j].ID
	})
	if limit > 0 && len(pending) > limit {
		pending = pending[:limit]
	}
	return pending, nil
}

func (m *Memory) find(id int64) (*memRow, error) {
	for _, r := range m.rows {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, errx.NewNotFound("outbox_row_missing", "outbox row not found")
}

// MarkPublished implements Store.
func (m *Memory) MarkPublished(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(id)
	if err != nil {
		return err
	}
	r.published = true
	return nil
}

// RecordFailure implements Store.
func (m *Memory) RecordFailure(_ context.Context, id int64, cause error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(id)
	if err != nil {
		return err
	}
	r.Attempts++
	if cause != nil {
		r.LastError = cause.Error()
	}
	return nil
}

// CountPending implements PendingCounter.
func (m *Memory) CountPending(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if !r.published {
			n++
		}
	}
	return n, nil
}
