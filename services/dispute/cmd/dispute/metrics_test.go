package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type counter func(ctx context.Context) (int64, error)

func (c counter) CountUnresolved(ctx context.Context) (int64, error) { return c(ctx) }

func TestOpenDisputesReportsTheCount(t *testing.T) {
	read := openDisputes(counter(func(context.Context) (int64, error) { return 4, nil }), time.Second)
	if v, ok := read(context.Background()); !ok || v != 4 {
		t.Fatalf("got %d, %v; want 4, true", v, ok)
	}
}

func TestOpenDisputesReportsNothingOnError(t *testing.T) {
	read := openDisputes(counter(func(context.Context) (int64, error) { return 0, errors.New("db down") }), time.Second)
	if _, ok := read(context.Background()); ok {
		t.Fatal("an error must report nothing, not zero")
	}
}

func TestOpenDisputesAppliesTheTimeout(t *testing.T) {
	read := openDisputes(counter(func(ctx context.Context) (int64, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	}), 10*time.Millisecond)
	start := time.Now()
	if _, ok := read(context.Background()); ok {
		t.Fatal("a timed-out count must report nothing")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("the timeout was not applied")
	}
}
