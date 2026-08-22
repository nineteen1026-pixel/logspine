package topic

import (
	"bytes"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
	"github.com/nineteen1026-pixel/logspine/internal/subscribe"
)

func managerConfig(dir string, names ...string) Options {
	cfg := testConfig(dir)
	cfg.Streams = names
	return Options{Config: cfg, Clock: clock.NewManualEpoch()}
}

func TestManagerOpenAndIndependentStreams(t *testing.T) {
	dir := t.TempDir()
	opts := managerConfig(dir, "a", "b")
	m, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	if got := m.Names(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("Names = %v, want [a b]", got)
	}
	if m.Len() != 2 {
		t.Fatalf("Len = %d, want 2", m.Len())
	}

	a, ok := m.Stream("a")
	if !ok {
		t.Fatalf("Stream(a) not found")
	}
	b, ok := m.Stream("b")
	if !ok {
		t.Fatalf("Stream(b) not found")
	}

	if _, err := a.Append([]byte("k"), []byte("v1")); err != nil {
		t.Fatalf("append a: %v", err)
	}
	if _, err := a.Append([]byte("k"), []byte("v2")); err != nil {
		t.Fatalf("append a: %v", err)
	}
	if _, err := b.Append([]byte("k"), []byte("v1")); err != nil {
		t.Fatalf("append b: %v", err)
	}

	if got := a.Stats().NextOffset; got != 2 {
		t.Fatalf("a.NextOffset = %d, want 2", got)
	}
	if got := b.Stats().NextOffset; got != 1 {
		t.Fatalf("b.NextOffset = %d, want 1", got)
	}

	dirA := opts.Config.StreamDir("a")
	dirB := opts.Config.StreamDir("b")
	if dirA == dirB {
		t.Fatalf("streams a and b share a directory: %s", dirA)
	}
	if filepath.Dir(dirA) != filepath.Dir(dirB) {
		t.Fatalf("stream directories are not siblings under Dir: %s vs %s", dirA, dirB)
	}
}

func TestManagerCreateAndDrop(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	if _, err := m.Create("a"); errs.KindOf(err) != errs.KindConflict {
		t.Fatalf("Create(existing) = %v, want KindConflict", err)
	}
	if _, err := m.Create("bad name!"); errs.KindOf(err) != errs.KindInvalid {
		t.Fatalf("Create(invalid name) = %v, want KindInvalid", err)
	}

	c, err := m.Create("c")
	if err != nil {
		t.Fatalf("Create(c): %v", err)
	}
	if _, err := c.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("append c: %v", err)
	}
	if !containsName(m.Names(), "c") {
		t.Fatalf("Names() = %v, want to contain c", m.Names())
	}

	if err := m.Drop("a"); err != nil {
		t.Fatalf("Drop(a): %v", err)
	}
	if containsName(m.Names(), "a") {
		t.Fatalf("Names() = %v, still contains dropped stream a", m.Names())
	}
	if err := m.Drop("a"); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Drop(a) again = %v, want KindNotFound", err)
	}
	if err := m.Drop("missing"); errs.KindOf(err) != errs.KindNotFound {
		t.Fatalf("Drop(missing) = %v, want KindNotFound", err)
	}
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestManagerStatsSorted(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "zebra", "alpha", "mid"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	stats := m.Stats()
	if len(stats) != 3 {
		t.Fatalf("Stats returned %d entries, want 3", len(stats))
	}
	if stats[0].Name != "alpha" || stats[1].Name != "mid" || stats[2].Name != "zebra" {
		t.Fatalf("Stats not sorted by name: %+v", stats)
	}
}

func TestManagerEnforceRetentionAggregates(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a", "b"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	a, _ := m.Stream("a")
	b, _ := m.Stream("b")
	for i := 0; i < 6; i++ {
		if _, err := a.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("append a: %v", err)
		}
		if _, err := b.Append([]byte("k"), []byte("v")); err != nil {
			t.Fatalf("append b: %v", err)
		}
	}
	if err := a.ObserveAck("r1", 6); err != nil {
		t.Fatalf("ObserveAck a: %v", err)
	}
	if err := b.ObserveAck("r1", 6); err != nil {
		t.Fatalf("ObserveAck b: %v", err)
	}

	deleted, err := m.EnforceRetention()
	if err != nil {
		t.Fatalf("EnforceRetention: %v", err)
	}
	if deleted == 0 {
		t.Fatalf("EnforceRetention deleted 0 segments across both streams")
	}
}

func TestManagerCloseIsIdempotentAndContinuesPastFailures(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a", "b"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	a, _ := m.Stream("a")
	b, _ := m.Stream("b")

	if _, err := b.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("append b: %v", err)
	}
	if err := b.ObserveAck("r1", 1); err != nil {
		t.Fatalf("ObserveAck b: %v", err)
	}

	// Force stream a's journal closed out from under Stream, without going
	// through Stream.Close, so Manager.Close's attempt to sync it fails
	// while stream b is still healthy.
	if err := a.Journal().Close(); err != nil {
		t.Fatalf("pre-close a's journal: %v", err)
	}

	if err := m.Close(); err == nil {
		t.Fatalf("Close = nil, want an error surfaced from stream a")
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close (idempotent) = %v, want nil", err)
	}

	if got := b.Checkpoint().StableOffset; got != 1 {
		t.Fatalf("stream b checkpoint StableOffset = %d, want 1 (b closed cleanly)", got)
	}
}

func TestManagerReopenPreservesData(t *testing.T) {
	dir := t.TempDir()
	opts := managerConfig(dir, "a")
	m, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	a, _ := m.Stream("a")
	if _, err := a.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := a.ObserveAck("r1", 1); err != nil {
		t.Fatalf("ObserveAck: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	m2, err := Open(opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer m2.Close()
	a2, ok := m2.Stream("a")
	if !ok {
		t.Fatalf("stream a missing after reopen")
	}
	recs, err := a2.Read(0, 10)
	if err != nil {
		t.Fatalf("Read after reopen: %v", err)
	}
	if len(recs) != 1 || !bytes.Equal(recs[0].Value, []byte("v")) {
		t.Fatalf("Read after reopen = %+v, want one record with value v", recs)
	}
}

func TestManagerSubscriptionsReceiveEvents(t *testing.T) {
	dir := t.TempDir()
	c := clock.NewManualEpoch()
	subs := subscribe.NewRegistry(4, c)
	cfg := testConfig(dir)
	cfg.Streams = []string{"a"}
	m, err := Open(Options{Config: cfg, Clock: c, Subscriptions: subs})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	sub, err := subs.Subscribe("a")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer subs.Unsubscribe(sub)

	a, _ := m.Stream("a")
	if _, err := a.Append([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("append: %v", err)
	}

	select {
	case ev := <-sub.Events():
		if ev.Stream != "a" || ev.Records != 1 {
			t.Fatalf("event = %+v, want Stream=a Records=1", ev)
		}
	default:
		t.Fatalf("no event delivered to subscriber")
	}
}

func TestManagerConcurrentAppendReadStats(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(managerConfig(dir, "a", "b"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	const goroutines = 6
	const perGoroutine = 15
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b"} {
		s, _ := m.Stream(name)
		wg.Add(goroutines * 2)
		for g := 0; g < goroutines; g++ {
			go func(s *Stream) {
				defer wg.Done()
				for i := 0; i < perGoroutine; i++ {
					if _, err := s.Append([]byte("k"), []byte("v")); err != nil {
						t.Errorf("Append: %v", err)
					}
				}
			}(s)
			go func() {
				defer wg.Done()
				for i := 0; i < perGoroutine; i++ {
					_ = m.Stats()
				}
			}()
		}
	}
	wg.Wait()

	for _, name := range []string{"a", "b"} {
		s, _ := m.Stream(name)
		if got := s.Stats().NextOffset; got != uint64(goroutines*perGoroutine) {
			t.Fatalf("%s.NextOffset = %d, want %d", name, got, goroutines*perGoroutine)
		}
	}
}
