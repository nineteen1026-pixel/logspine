package clock

import (
	"sync"
	"testing"
	"time"
)

func TestManualAdvance(t *testing.T) {
	m := NewManualEpoch()
	if got := m.Now(); !got.Equal(Epoch) {
		t.Fatalf("Now() = %v, want %v", got, Epoch)
	}
	m.Advance(2 * time.Second)
	if got := m.Since(Epoch); got != 2*time.Second {
		t.Fatalf("Since() = %v, want 2s", got)
	}
	m.Advance(-time.Hour)
	if got := m.Since(Epoch); got != 2*time.Second {
		t.Fatalf("negative advance moved the clock: %v", got)
	}
}

func TestManualSet(t *testing.T) {
	m := NewManualEpoch()
	want := Epoch.Add(time.Hour)
	m.Set(want)
	if got := m.Now(); !got.Equal(want) {
		t.Fatalf("Now() = %v, want %v", got, want)
	}
}

func TestManualConcurrent(t *testing.T) {
	m := NewManualEpoch()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				m.Advance(time.Millisecond)
				_ = m.Now()
			}
		}()
	}
	wg.Wait()
	if got := m.Since(Epoch); got != 800*time.Millisecond {
		t.Fatalf("Since() = %v, want 800ms", got)
	}
}

func TestSystemMovesForward(t *testing.T) {
	c := NewSystem()
	start := c.Now()
	if c.Since(start) < 0 {
		t.Fatal("Since() returned a negative duration")
	}
}

func TestUnixNanoRoundTrip(t *testing.T) {
	if got := UnixNano(time.Time{}); got != 0 {
		t.Fatalf("UnixNano(zero) = %d, want 0", got)
	}
	if got := FromUnixNano(0); !got.IsZero() {
		t.Fatalf("FromUnixNano(0) = %v, want zero", got)
	}
	ns := UnixNano(Epoch)
	if got := FromUnixNano(ns); !got.Equal(Epoch) {
		t.Fatalf("round trip = %v, want %v", got, Epoch)
	}
}

func TestElapsed(t *testing.T) {
	m := NewManualEpoch()
	if !Elapsed(m, time.Time{}, time.Hour) {
		t.Fatal("zero from should be treated as elapsed")
	}
	from := m.Now()
	if Elapsed(m, from, time.Second) {
		t.Fatal("no time has passed yet")
	}
	m.Advance(time.Second)
	if !Elapsed(m, from, time.Second) {
		t.Fatal("exactly the interval should count as elapsed")
	}
	if !Elapsed(m, from, 0) {
		t.Fatal("zero interval should always be elapsed")
	}
}
