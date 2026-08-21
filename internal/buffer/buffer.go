// Package buffer provides the pooled byte buffers used on the append path.
//
// Encoding a record needs a scratch slice whose size depends on the payload.
// Allocating one per append shows up immediately under load, so the writer
// borrows from a pool and returns the buffer once the bytes have reached the
// segment file.
package buffer

import "sync"

// DefaultCapacity is the capacity a freshly created buffer starts with.
const DefaultCapacity = 4096

// maxRetained bounds the capacity a buffer may have and still go back into
// the pool. A single oversized record must not pin megabytes for the rest of
// the process lifetime.
const maxRetained = 1 << 20

// Buffer is a growable byte slice with append helpers.
type Buffer struct {
	b []byte
}

// New returns a Buffer with at least the requested capacity.
func New(capacity int) *Buffer {
	if capacity < 0 {
		capacity = 0
	}
	return &Buffer{b: make([]byte, 0, capacity)}
}

// Len reports how many bytes the buffer holds.
func (b *Buffer) Len() int { return len(b.b) }

// Cap reports the current capacity.
func (b *Buffer) Cap() int { return cap(b.b) }

// Bytes returns the accumulated bytes. The result aliases the buffer and is
// only valid until the next mutation.
func (b *Buffer) Bytes() []byte { return b.b }

// Reset clears the contents while keeping the capacity.
func (b *Buffer) Reset() { b.b = b.b[:0] }

// Append copies p into the buffer.
func (b *Buffer) Append(p []byte) { b.b = append(b.b, p...) }

// AppendString copies s into the buffer.
func (b *Buffer) AppendString(s string) { b.b = append(b.b, s...) }

// AppendByte copies a single byte into the buffer.
func (b *Buffer) AppendByte(c byte) { b.b = append(b.b, c) }

// Write makes Buffer an io.Writer.
func (b *Buffer) Write(p []byte) (int, error) {
	b.b = append(b.b, p...)
	return len(p), nil
}

// Grow makes room for n more bytes without changing the length.
func (b *Buffer) Grow(n int) {
	if n <= 0 {
		return
	}
	if cap(b.b)-len(b.b) >= n {
		return
	}
	grown := make([]byte, len(b.b), len(b.b)+n)
	copy(grown, b.b)
	b.b = grown
}

// Truncate shortens the buffer to n bytes. A length beyond the current one
// is ignored, and a negative length clears the buffer.
func (b *Buffer) Truncate(n int) {
	switch {
	case n < 0:
		b.b = b.b[:0]
	case n < len(b.b):
		b.b = b.b[:n]
	}
}

// Clone returns an independent copy of the accumulated bytes.
func (b *Buffer) Clone() []byte {
	out := make([]byte, len(b.b))
	copy(out, b.b)
	return out
}

// Pool hands out reusable buffers.
type Pool struct {
	pool sync.Pool
}

// NewPool returns a Pool whose buffers start at DefaultCapacity.
func NewPool() *Pool {
	return NewPoolWithCapacity(DefaultCapacity)
}

// NewPoolWithCapacity returns a Pool whose buffers start at the given
// capacity.
func NewPoolWithCapacity(capacity int) *Pool {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	p := &Pool{}
	p.pool.New = func() any { return New(capacity) }
	return p
}

// Get borrows an empty buffer.
func (p *Pool) Get() *Buffer {
	buf, ok := p.pool.Get().(*Buffer)
	if !ok || buf == nil {
		return New(DefaultCapacity)
	}
	buf.Reset()
	return buf
}

// Put returns a buffer to the pool. Oversized and nil buffers are dropped.
func (p *Pool) Put(buf *Buffer) {
	if buf == nil || buf.Cap() > maxRetained {
		return
	}
	buf.Reset()
	p.pool.Put(buf)
}

// Shared is the process wide pool used by the append path.
var Shared = NewPool()
