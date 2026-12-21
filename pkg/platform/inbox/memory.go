package inbox

import (
	"context"
	"sync"
)

type key struct{ eventID, consumer string }

// Memory is an in-memory Store for unit tests.
type Memory struct {
	mu   sync.Mutex
	done map[key]struct{}
}

var _ Store = (*Memory)(nil)

// NewMemory returns an empty store.
func NewMemory() *Memory { return &Memory{done: map[key]struct{}{}} }

// Seen implements Store.
func (m *Memory) Seen(_ context.Context, eventID, consumer string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.done[key{eventID, consumer}]
	return ok, nil
}

// Record implements Store.
func (m *Memory) Record(_ context.Context, eventID, consumer string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.done[key{eventID, consumer}] = struct{}{}
	return nil
}
