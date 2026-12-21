package clock

import (
	"sync"
	"testing"
	"time"
)

func TestSystemIsUTCAndCurrent(t *testing.T) {
	var c Clock = System{}
	before := time.Now()
	got := c.Now()
	if got.Location() != time.UTC {
		t.Fatalf("location %v", got.Location())
	}
	if got.Before(before.Add(-time.Second)) || got.After(time.Now().Add(time.Second)) {
		t.Fatalf("not current: %v", got)
	}
}

func TestFakeSetAndAdvance(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := NewFake(start)
	var c Clock = f
	if !c.Now().Equal(start) {
		t.Fatalf("start %v", c.Now())
	}
	f.Advance(90 * time.Minute)
	if want := start.Add(90 * time.Minute); !f.Now().Equal(want) {
		t.Fatalf("advance: %v want %v", f.Now(), want)
	}
	next := time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC)
	f.Set(next)
	if !f.Now().Equal(next) {
		t.Fatal("set")
	}
}

func TestFakeZeroValueUsable(t *testing.T) {
	var f Fake
	f.Advance(time.Hour)
	if f.Now().Sub(time.Time{}) != time.Hour {
		t.Fatal("zero value")
	}
}

func TestFakeConcurrent(t *testing.T) {
	f := NewFake(time.Unix(0, 0).UTC())
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.Advance(time.Second); _ = f.Now() }()
	}
	wg.Wait()
	if f.Now().Unix() != 50 {
		t.Fatalf("got %d", f.Now().Unix())
	}
}
