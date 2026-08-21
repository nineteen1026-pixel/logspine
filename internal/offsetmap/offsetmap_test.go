package offsetmap

import (
	"sync"
	"testing"
)

func TestNewCapacityFallback(t *testing.T) {
	if got := New(0).Capacity(); got != DefaultCapacity {
		t.Fatalf("New(0).Capacity() = %d, want %d", got, DefaultCapacity)
	}
	if got := New(-5).Capacity(); got != DefaultCapacity {
		t.Fatalf("New(-5).Capacity() = %d, want %d", got, DefaultCapacity)
	}
	if got := New(8).Capacity(); got != 8 {
		t.Fatalf("New(8).Capacity() = %d, want 8", got)
	}
}

func TestPutGetHitsAndMisses(t *testing.T) {
	m := New(4)
	m.Put(10, Location{SegmentBase: 0, Position: 100})

	if loc, ok := m.Get(10); !ok || loc.Position != 100 {
		t.Fatalf("Get(10) = %+v, %v, want position 100 true", loc, ok)
	}
	if _, ok := m.Get(99); ok {
		t.Fatal("Get(99) should miss")
	}
	if h := m.Hits(); h != 1 {
		t.Fatalf("Hits() = %d, want 1", h)
	}
	if miss := m.Misses(); miss != 1 {
		t.Fatalf("Misses() = %d, want 1", miss)
	}
}

func TestPutOverwritesExistingOffset(t *testing.T) {
	m := New(4)
	m.Put(5, Location{Position: 1})
	m.Put(5, Location{Position: 2})
	if loc, _ := m.Get(5); loc.Position != 2 {
		t.Fatalf("Get(5).Position = %d, want 2", loc.Position)
	}
	if m.Len() != 1 {
		t.Fatalf("Len() = %d, want 1 after overwrite", m.Len())
	}
}

func TestPutEvictsSmallestOffset(t *testing.T) {
	m := New(3)
	m.Put(30, Location{Position: 30})
	m.Put(10, Location{Position: 10})
	m.Put(20, Location{Position: 20})
	if m.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", m.Len())
	}
	m.Put(40, Location{Position: 40})
	if m.Len() != 3 {
		t.Fatalf("Len() after eviction = %d, want 3", m.Len())
	}
	if _, ok := m.Get(10); ok {
		t.Fatal("smallest offset 10 should have been evicted")
	}
	for _, off := range []uint64{20, 30, 40} {
		if _, ok := m.Get(off); !ok {
			t.Fatalf("offset %d should still be cached", off)
		}
	}
}

func TestNearest(t *testing.T) {
	m := New(8)
	m.Put(10, Location{Position: 10})
	m.Put(20, Location{Position: 20})
	m.Put(30, Location{Position: 30})

	if off, loc, ok := m.Nearest(25); !ok || off != 20 || loc.Position != 20 {
		t.Fatalf("Nearest(25) = %d, %+v, %v", off, loc, ok)
	}
	if off, loc, ok := m.Nearest(30); !ok || off != 30 || loc.Position != 30 {
		t.Fatalf("Nearest(30) = %d, %+v, %v", off, loc, ok)
	}
	if _, _, ok := m.Nearest(5); ok {
		t.Fatal("Nearest below the smallest cached offset should report false")
	}
	before := m.Hits() + m.Misses()
	m.Nearest(25)
	if after := m.Hits() + m.Misses(); after != before {
		t.Fatal("Nearest must not affect Hits or Misses")
	}
}

func TestDropSegment(t *testing.T) {
	m := New(8)
	m.Put(10, Location{SegmentBase: 0, Position: 10})
	m.Put(20, Location{SegmentBase: 0, Position: 20})
	m.Put(30, Location{SegmentBase: 30, Position: 0})

	removed := m.DropSegment(0)
	if removed != 2 {
		t.Fatalf("DropSegment removed = %d, want 2", removed)
	}
	if m.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", m.Len())
	}
	if _, ok := m.Get(30); !ok {
		t.Fatal("offset from the untouched segment should remain cached")
	}
	if removed := m.DropSegment(0); removed != 0 {
		t.Fatalf("DropSegment on an already empty segment = %d, want 0", removed)
	}
}

func TestClear(t *testing.T) {
	m := New(4)
	m.Put(1, Location{})
	m.Get(1)
	m.Get(2)
	m.Clear()
	if m.Len() != 0 {
		t.Fatalf("Len() after Clear = %d, want 0", m.Len())
	}
	if _, _, ok := m.Nearest(1); ok {
		t.Fatal("Nearest should find nothing after Clear")
	}
	if m.Hits() == 0 || m.Misses() == 0 {
		t.Fatal("Clear should not reset the hit and miss counters")
	}
}

func TestConcurrentAccess(t *testing.T) {
	m := New(64)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i uint64) {
			defer wg.Done()
			m.Put(i, Location{Position: int64(i)})
			m.Get(i)
			m.Nearest(i)
			m.DropSegment(i)
			m.Len()
			m.Hits()
			m.Misses()
		}(uint64(i))
	}
	wg.Wait()
}
