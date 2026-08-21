package subscribe

import (
	"sync"
	"testing"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestNewRegistryDefaultBuffer(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(0, c)
	sub, err := r.Subscribe("")
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	if cap(sub.Events()) != DefaultBuffer {
		t.Fatalf("channel cap = %d, want %d", cap(sub.Events()), DefaultBuffer)
	}
}

func TestWildcardSubscriptionReceivesEverything(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	sub, err := r.Subscribe("")
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}

	r.Publish(Event{Stream: "a", HighWatermark: 1})
	r.Publish(Event{Stream: "b", HighWatermark: 2})

	ev1 := <-sub.Events()
	ev2 := <-sub.Events()
	if ev1.Stream != "a" || ev2.Stream != "b" {
		t.Fatalf("wildcard subscription got streams %q, %q, want a, b", ev1.Stream, ev2.Stream)
	}
}

func TestExactSubscriptionOnlyReceivesItsStream(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	sub, err := r.Subscribe("orders")
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}

	delivered := r.Publish(Event{Stream: "payments", HighWatermark: 1})
	if delivered != 0 {
		t.Fatalf("Publish to a non-matching stream delivered %d, want 0", delivered)
	}
	delivered = r.Publish(Event{Stream: "orders", HighWatermark: 2})
	if delivered != 1 {
		t.Fatalf("Publish to matching stream delivered %d, want 1", delivered)
	}

	select {
	case ev := <-sub.Events():
		if ev.Stream != "orders" || ev.HighWatermark != 2 {
			t.Fatalf("got %+v, want stream=orders hw=2", ev)
		}
	default:
		t.Fatalf("expected an event on the channel")
	}
}

func TestPublishFillsAtUnixNanoFromClock(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(1, c)
	sub, _ := r.Subscribe("s")

	c.Advance(1000)
	r.Publish(Event{Stream: "s"})
	ev := <-sub.Events()
	if ev.AtUnixNano != clock.UnixNano(c.Now()) {
		t.Fatalf("AtUnixNano = %d, want %d", ev.AtUnixNano, clock.UnixNano(c.Now()))
	}

	explicit := int64(42)
	r.Publish(Event{Stream: "s", AtUnixNano: explicit})
	ev2 := <-sub.Events()
	if ev2.AtUnixNano != explicit {
		t.Fatalf("AtUnixNano = %d, want explicit value %d preserved", ev2.AtUnixNano, explicit)
	}
}

func TestPublishDropsWhenBufferFullWithoutBlocking(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(2, c)
	sub, err := r.Subscribe("s")
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}

	// Fill the buffer, then publish one more that must be dropped rather
	// than block the caller.
	r.Publish(Event{Stream: "s"})
	r.Publish(Event{Stream: "s"})
	delivered := r.Publish(Event{Stream: "s"})
	if delivered != 0 {
		t.Fatalf("Publish into a full buffer delivered %d, want 0", delivered)
	}
	if got := sub.Dropped(); got != 1 {
		t.Fatalf("Dropped() = %d, want 1", got)
	}

	// Drain one slot and confirm dropping keeps counting rather than
	// resuming delivery to a stale reader.
	<-sub.Events()
	r.Publish(Event{Stream: "s"})
	r.Publish(Event{Stream: "s"})
	if got := sub.Dropped(); got != 2 {
		t.Fatalf("Dropped() after second overflow = %d, want 2", got)
	}
}

func TestUnsubscribeClosesChannelAndIsIdempotent(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(1, c)
	sub, _ := r.Subscribe("s")

	r.Unsubscribe(sub)
	if _, ok := <-sub.Events(); ok {
		t.Fatalf("channel was not closed after Unsubscribe")
	}
	// Repeated Unsubscribe of the same subscription must not panic.
	r.Unsubscribe(sub)
	// Unsubscribe of nil must be safe too.
	r.Unsubscribe(nil)

	if got := r.Count(""); got != 0 {
		t.Fatalf("Count(\"\") after Unsubscribe = %d, want 0", got)
	}
}

func TestUnsubscribeRemovesFromDelivery(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	sub, _ := r.Subscribe("s")
	r.Unsubscribe(sub)

	delivered := r.Publish(Event{Stream: "s"})
	if delivered != 0 {
		t.Fatalf("Publish after Unsubscribe delivered %d, want 0", delivered)
	}
}

func TestSubscribeAfterCloseFails(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	r.Close()

	_, err := r.Subscribe("s")
	if errs.KindOf(err) != errs.KindClosed {
		t.Fatalf("Subscribe() after Close kind = %v, want KindClosed", errs.KindOf(err))
	}
	if !r.Closed() {
		t.Fatalf("Closed() = false after Close")
	}
}

func TestCloseClosesLiveSubscriptionsAndIsIdempotent(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	sub, _ := r.Subscribe("s")

	r.Close()
	if _, ok := <-sub.Events(); ok {
		t.Fatalf("subscription channel not closed by Registry.Close")
	}
	// Second Close must not panic or double-close any channel.
	r.Close()
}

func TestCountDistinguishesWildcardAndExact(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)
	r.Subscribe("")
	r.Subscribe("a")
	r.Subscribe("a")
	r.Subscribe("b")

	if got := r.Count(""); got != 4 {
		t.Fatalf("Count(\"\") = %d, want 4", got)
	}
	if got := r.Count("a"); got != 2 {
		t.Fatalf("Count(\"a\") = %d, want 2", got)
	}
	if got := r.Count("b"); got != 1 {
		t.Fatalf("Count(\"b\") = %d, want 1", got)
	}
	if got := r.Count("missing"); got != 0 {
		t.Fatalf("Count(\"missing\") = %d, want 0", got)
	}
}

func TestConcurrentPublishSubscribeUnsubscribe(t *testing.T) {
	c := clock.NewManualEpoch()
	r := NewRegistry(4, c)

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers * 3)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				r.Publish(Event{Stream: "s", HighWatermark: uint64(j)})
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				sub, err := r.Subscribe("s")
				if err != nil {
					return
				}
				select {
				case <-sub.Events():
				default:
				}
				r.Unsubscribe(sub)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = r.Count("s")
			}
		}()
	}
	wg.Wait()
	r.Close()
}
