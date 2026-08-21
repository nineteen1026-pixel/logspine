package metrics

import (
	"sync"
	"testing"
)

func TestCounterAdd(t *testing.T) {
	var c Counter
	c.Add(5)
	c.Add(3)
	if got := c.Value(); got != 8 {
		t.Fatalf("Value() = %d, want 8", got)
	}
	c.Add(-100)
	if got := c.Value(); got != 8 {
		t.Fatalf("negative Add changed value: got %d, want 8", got)
	}
	c.Inc()
	if got := c.Value(); got != 9 {
		t.Fatalf("Value() after Inc = %d, want 9", got)
	}
}

func TestGaugeSetAndAdd(t *testing.T) {
	var g Gauge
	g.Set(10)
	if got := g.Value(); got != 10 {
		t.Fatalf("Value() = %d, want 10", got)
	}
	g.Add(-4)
	if got := g.Value(); got != 6 {
		t.Fatalf("Value() after Add(-4) = %d, want 6", got)
	}
	g.Add(4)
	if got := g.Value(); got != 10 {
		t.Fatalf("Value() after Add(4) = %d, want 10", got)
	}
}

func TestRegistryCounterSameInstance(t *testing.T) {
	r := NewRegistry()
	a := r.Counter("appends")
	b := r.Counter("appends")
	if a != b {
		t.Fatalf("Counter returned different instances for the same name")
	}
	a.Inc()
	if got := b.Value(); got != 1 {
		t.Fatalf("shared counter Value() = %d, want 1", got)
	}
}

func TestRegistryGaugeSameInstance(t *testing.T) {
	r := NewRegistry()
	a := r.Gauge("bytes")
	b := r.Gauge("bytes")
	if a != b {
		t.Fatalf("Gauge returned different instances for the same name")
	}
}

func TestRegistryGaugeNameTakenByCounter(t *testing.T) {
	r := NewRegistry()
	r.Counter("dual")
	g1 := r.Gauge("dual")
	g2 := r.Gauge("dual")
	if g1 == g2 {
		t.Fatalf("Gauge should return distinct unregistered instances when the name is a counter")
	}
	g1.Set(42)
	if got := g1.Value(); got != 42 {
		t.Fatalf("unregistered Gauge did not retain its own value: got %d", got)
	}
	names := r.Names()
	if len(names) != 1 || names[0] != "dual" {
		t.Fatalf("Names() = %v, want [dual]", names)
	}
}

func TestRegistryNamesSorted(t *testing.T) {
	r := NewRegistry()
	r.Counter("zeta")
	r.Gauge("alpha")
	r.Counter("mid")
	names := r.Names()
	want := []string{"alpha", "mid", "zeta"}
	if len(names) != len(want) {
		t.Fatalf("Names() = %v, want %v", names, want)
	}
	for i, n := range want {
		if names[i] != n {
			t.Fatalf("Names()[%d] = %s, want %s", i, names[i], n)
		}
	}
}

func TestRegistrySnapshotSorted(t *testing.T) {
	r := NewRegistry()
	r.Counter("b_count").Add(2)
	r.Gauge("a_gauge").Set(7)
	r.Counter("c_count").Add(3)

	snap := r.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("Snapshot() len = %d, want 3", len(snap))
	}
	wantNames := []string{"a_gauge", "b_count", "c_count"}
	for i, s := range snap {
		if s.Name != wantNames[i] {
			t.Fatalf("Snapshot()[%d].Name = %s, want %s", i, s.Name, wantNames[i])
		}
	}
	if snap[0].Kind != "gauge" || snap[0].Value != 7 {
		t.Fatalf("Snapshot()[0] = %+v, want gauge/7", snap[0])
	}
	if snap[1].Kind != "counter" || snap[1].Value != 2 {
		t.Fatalf("Snapshot()[1] = %+v, want counter/2", snap[1])
	}

	// Repeated snapshots of an unchanged registry must be identical.
	snap2 := r.Snapshot()
	for i := range snap {
		if snap[i] != snap2[i] {
			t.Fatalf("Snapshot() is not deterministic: %+v vs %+v", snap, snap2)
		}
	}
}

func TestRegistryReset(t *testing.T) {
	r := NewRegistry()
	r.Counter("x").Add(1)
	r.Gauge("y").Set(2)
	r.Reset()
	if names := r.Names(); len(names) != 0 {
		t.Fatalf("Names() after Reset = %v, want empty", names)
	}
	if snap := r.Snapshot(); len(snap) != 0 {
		t.Fatalf("Snapshot() after Reset = %v, want empty", snap)
	}
	// A fresh Counter obtained under the same name after Reset starts at zero.
	if got := r.Counter("x").Value(); got != 0 {
		t.Fatalf("Counter after Reset = %d, want 0", got)
	}
}

func TestRegistryConcurrentAccess(t *testing.T) {
	r := NewRegistry()
	const goroutines = 32
	const perGoroutine = 200

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < perGoroutine; j++ {
				r.Counter("hits").Inc()
				r.Gauge("live").Add(1)
				r.Gauge("live").Add(-1)
				_ = r.Names()
				_ = r.Snapshot()
			}
		}()
	}
	wg.Wait()

	want := int64(goroutines * perGoroutine)
	if got := r.Counter("hits").Value(); got != want {
		t.Fatalf("Counter(hits).Value() = %d, want %d", got, want)
	}
	if got := r.Gauge("live").Value(); got != 0 {
		t.Fatalf("Gauge(live).Value() = %d, want 0", got)
	}
}
