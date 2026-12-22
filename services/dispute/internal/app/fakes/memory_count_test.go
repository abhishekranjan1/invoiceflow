package fakes

import (
	"context"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

func TestMemoryCountUnresolvedAcrossTenants(t *testing.T) {
	m := NewMemory()
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	mk := func(id, tenant, inv string) *domain.Dispute {
		d, err := domain.New(id, tenant, inv, "r", domain.Money{Amount: 100, Currency: "USD"}, "u", now)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b, c := mk("dsp_1", "t1", "i1"), mk("dsp_2", "t2", "i2"), mk("dsp_3", "t1", "i3")
	for _, d := range []*domain.Dispute{a, b, c} {
		if err := m.Save(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Resolve(domain.OutcomeRejected, nil, "u", now); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n, _ := m.CountUnresolved(ctx); n != 2 {
		t.Fatalf("unresolved = %d, want 2", n)
	}
}
