package postgres

import (
	"reflect"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

func TestMapperRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   ports.Delivery
	}{
		{"sent", ports.Delivery{
			ID: "dlv_1", TenantID: "t1", CommandID: "c1", InvoiceID: "inv1", Step: 1,
			RecipientMasked: "a***@example.com", Status: ports.StatusSent, SentAt: &at,
			CreatedAt: at, UpdatedAt: at, Version: 1,
		}},
		{"failed with error", ports.Delivery{
			ID: "dlv_2", TenantID: "t1", CommandID: "c2", InvoiceID: "inv1", Step: 3,
			RecipientMasked: "b***@example.com", Status: ports.StatusFailed, Error: "smtp down",
			CreatedAt: at, UpdatedAt: at, Version: 2,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FromRow(ToRow(tc.in, tc.in.TenantID))
			if !reflect.DeepEqual(got, tc.in) {
				t.Fatalf("round trip\n got %+v\nwant %+v", got, tc.in)
			}
		})
	}
}

func TestFromRowStatus(t *testing.T) {
	for _, s := range []string{ports.StatusSent, ports.StatusFailed} {
		if got := FromRow(DeliveryRow{Status: s}).Status; got != s {
			t.Errorf("status %q mapped to %q", s, got)
		}
	}
}

func TestToRowErrorAndTenant(t *testing.T) {
	if r := ToRow(ports.Delivery{}, "t9"); r.Error != nil || r.TenantID != "t9" {
		t.Errorf("empty error must be NULL and tenant taken from argument: %+v", r)
	}
	if r := ToRow(ports.Delivery{Error: "x"}, "t"); r.Error == nil || *r.Error != "x" {
		t.Errorf("error not kept: %+v", r)
	}
}

func TestTenantFor(t *testing.T) {
	if got := tenantFor("", "ctx"); got != "ctx" {
		t.Errorf("got %q", got)
	}
	if got := tenantFor("own", "ctx"); got != "own" {
		t.Errorf("got %q", got)
	}
	if got := tenantFor("", ""); got != DefaultTenant {
		t.Errorf("got %q", got)
	}
}
