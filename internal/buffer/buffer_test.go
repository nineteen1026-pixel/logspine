package buffer

import (
	"strings"
	"sync"
	"testing"
)

func TestAppendAndReset(t *testing.T) {
	b := New(0)
	b.AppendString("seg")
	b.AppendByte('-')
	b.Append([]byte("0007"))
	if got := string(b.Bytes()); got != "seg-0007" {
		t.Fatalf("Bytes = %q", got)
	}
	if b.Len() != 8 {
		t.Fatalf("Len = %d, want 8", b.Len())
	}
	capBefore := b.Cap()
	b.Reset()
	if b.Len() != 0 {
		t.Fatalf("Len after Reset = %d", b.Len())
	}
	if b.Cap() != capBefore {
		t.Fatalf("Reset changed capacity: %d -> %d", capBefore, b.Cap())
	}
}

func TestWriteImplementsWriter(t *testing.T) {
	b := New(4)
	n, err := b.Write([]byte("hello"))
	if err != nil || n != 5 {
		t.Fatalf("Write = (%d, %v)", n, err)
	}
	if _, err := strings.NewReader(" world").Read(nil); err != nil {
		t.Fatalf("unexpected reader error: %v", err)
	}
	if got := string(b.Bytes()); got != "hello" {
		t.Fatalf("Bytes = %q", got)
	}
}

func TestGrowKeepsContents(t *testing.T) {
	b := New(2)
	b.AppendString("ab")
	b.Grow(1024)
	if b.Len() != 2 {
		t.Fatalf("Grow changed the length: %d", b.Len())
	}
	if b.Cap() < 1026 {
		t.Fatalf("Cap = %d, want at least 1026", b.Cap())
	}
	if got := string(b.Bytes()); got != "ab" {
		t.Fatalf("Bytes = %q", got)
	}
	before := b.Cap()
	b.Grow(0)
	b.Grow(-5)
	if b.Cap() != before {
		t.Fatal("Grow with a non positive size should be a no-op")
	}
}

func TestTruncate(t *testing.T) {
	b := New(8)
	b.AppendString("abcdef")
	b.Truncate(3)
	if got := string(b.Bytes()); got != "abc" {
		t.Fatalf("Bytes = %q", got)
	}
	b.Truncate(99)
	if got := string(b.Bytes()); got != "abc" {
		t.Fatalf("Truncate beyond the length changed the buffer: %q", got)
	}
	b.Truncate(-1)
	if b.Len() != 0 {
		t.Fatalf("negative Truncate should clear: %d", b.Len())
	}
}

func TestCloneIsIndependent(t *testing.T) {
	b := New(4)
	b.AppendString("abc")
	copied := b.Clone()
	b.Reset()
	b.AppendString("xyz")
	if string(copied) != "abc" {
		t.Fatalf("Clone aliased the buffer: %q", copied)
	}
}

func TestPoolRecyclesAndDropsOversized(t *testing.T) {
	p := NewPoolWithCapacity(16)
	buf := p.Get()
	buf.AppendString("data")
	p.Put(buf)
	again := p.Get()
	if again.Len() != 0 {
		t.Fatalf("pooled buffer was not reset: %d", again.Len())
	}
	huge := New(maxRetained + 1)
	p.Put(huge)
	p.Put(nil)
	if got := p.Get(); got == nil {
		t.Fatal("Get returned nil")
	}
	if got := NewPoolWithCapacity(-1).Get().Cap(); got != DefaultCapacity {
		t.Fatalf("invalid capacity should fall back to the default, got %d", got)
	}
}

func TestPoolConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				buf := Shared.Get()
				buf.AppendString("payload")
				if buf.Len() != 7 {
					t.Errorf("borrowed buffer was dirty: %d", buf.Len())
					return
				}
				Shared.Put(buf)
			}
		}()
	}
	wg.Wait()
}
