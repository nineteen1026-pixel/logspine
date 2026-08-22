package health

import (
	"sync"
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
)

func TestStatusString(t *testing.T) {
	cases := map[Status]string{
		StatusUnknown:  "unknown",
		StatusHealthy:  "healthy",
		StatusDegraded: "degraded",
		StatusFailed:   "failed",
		Status(99):     "unknown",
	}
	for st, want := range cases {
		if got := st.String(); got != want {
			t.Fatalf("Status(%d).String() = %q, want %q", int(st), got, want)
		}
	}
}

func TestStatusSeverityOrder(t *testing.T) {
	order := []Status{StatusHealthy, StatusUnknown, StatusDegraded, StatusFailed}
	for i := 0; i < len(order); i++ {
		for j := 0; j < len(order); j++ {
			want := i > j
			if got := order[i].WorseThan(order[j]); got != want {
				t.Fatalf("%v.WorseThan(%v) = %v, want %v", order[i], order[j], got, want)
			}
		}
	}
}

func TestSetIgnoresEmptyName(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	r.Set("", StatusFailed, "should not be recorded")
	if r.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", r.Len())
	}
}

func TestSetGetClear(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewReporter(c)
	r.Set("journal", StatusHealthy, "ok")

	got, ok := r.Get("journal")
	if !ok {
		t.Fatal("Get(\"journal\") should find the reported check")
	}
	if got.Status != StatusHealthy || got.Detail != "ok" {
		t.Fatalf("unexpected check: %+v", got)
	}
	if got.AtUnixNano != clock.UnixNano(c.Now()) {
		t.Fatalf("AtUnixNano = %d, want %d", got.AtUnixNano, clock.UnixNano(c.Now()))
	}

	r.Set("journal", StatusFailed, "disk full")
	got, _ = r.Get("journal")
	if got.Status != StatusFailed || got.Detail != "disk full" {
		t.Fatalf("Set should overwrite the previous report: %+v", got)
	}

	r.Clear("journal")
	if _, ok := r.Get("journal"); ok {
		t.Fatal("Clear should remove the check")
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("Get on an unknown name should report false")
	}
}

func TestChecksSortedByName(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	r.Set("zeta", StatusHealthy, "")
	r.Set("alpha", StatusHealthy, "")
	r.Set("mid", StatusHealthy, "")

	checks := r.Checks()
	if len(checks) != 3 {
		t.Fatalf("Checks() len = %d, want 3", len(checks))
	}
	names := []string{checks[0].Name, checks[1].Name, checks[2].Name}
	want := []string{"alpha", "mid", "zeta"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("Checks() order = %v, want %v", names, want)
		}
	}
}

func TestOverallWithNoChecksIsUnknown(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	if got := r.Overall(); got != StatusUnknown {
		t.Fatalf("Overall() on empty Reporter = %v, want unknown", got)
	}
}

func TestOverallPicksWorst(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	r.Set("a", StatusHealthy, "")
	r.Set("b", StatusDegraded, "")
	r.Set("c", StatusUnknown, "")
	if got := r.Overall(); got != StatusDegraded {
		t.Fatalf("Overall() = %v, want degraded", got)
	}
	r.Set("d", StatusFailed, "")
	if got := r.Overall(); got != StatusFailed {
		t.Fatalf("Overall() = %v, want failed", got)
	}
}

func TestOverallAllHealthy(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	r.Set("a", StatusHealthy, "")
	r.Set("b", StatusHealthy, "")
	if got := r.Overall(); got != StatusHealthy {
		t.Fatalf("Overall() = %v, want healthy", got)
	}
}

func TestStale(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewReporter(c)
	r.Set("fresh", StatusHealthy, "")
	c.Advance(2 * time.Minute)
	r.Set("also-fresh", StatusHealthy, "")

	stale := r.Stale(time.Minute)
	want := []string{"fresh"}
	if len(stale) != len(want) || stale[0] != want[0] {
		t.Fatalf("Stale(1m) = %v, want %v", stale, want)
	}

	if got := r.Stale(24 * time.Hour); len(got) != 0 {
		t.Fatalf("Stale(24h) = %v, want none", got)
	}
}

func TestLen(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	if r.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", r.Len())
	}
	r.Set("a", StatusHealthy, "")
	r.Set("b", StatusHealthy, "")
	if r.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", r.Len())
	}
}

func TestConcurrentAccess(t *testing.T) {
	r := NewReporter(clock.NewManualEpoch())
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "check"
			r.Set(name, StatusHealthy, "")
			r.Get(name)
			r.Checks()
			r.Overall()
			r.Stale(time.Second)
			r.Len()
			if i%2 == 0 {
				r.Clear(name)
			}
		}(i)
	}
	wg.Wait()
}
