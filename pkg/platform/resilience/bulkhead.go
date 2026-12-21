package resilience

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// Bulkhead caps concurrent calls to one downstream so a slow one cannot eat every goroutine.
type Bulkhead struct {
	name string
	sem  chan struct{}
}

// NewBulkhead allows at most max concurrent calls (at least 1).
func NewBulkhead(name string, max int) *Bulkhead {
	if max < 1 {
		max = 1
	}
	return &Bulkhead{name: name, sem: make(chan struct{}, max)}
}

// Do runs fn in a free slot, or at once returns a "dependency.too_busy" error when none is free.
func (b *Bulkhead) Do(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
		return fn()
	default:
		return errx.NewUnavailable("dependency.too_busy", "Too many concurrent calls to a dependency")
	}
}
