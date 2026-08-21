package flush

import (
	"testing"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/errs"
)

func TestDefaultPolicy(t *testing.T) {
	p := DefaultPolicy()
	if p.MaxBytes != 1<<20 || p.MaxRecords != 1024 || p.MaxInterval != 200*time.Millisecond {
		t.Fatalf("DefaultPolicy() = %+v, unexpected values", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultPolicy().Validate() = %v, want nil", err)
	}
}

func TestPolicyValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Policy
		want errs.Kind
	}{
		{"negative bytes", Policy{MaxBytes: -1, MaxRecords: 1}, errs.KindInvalid},
		{"negative records", Policy{MaxRecords: -1}, errs.KindInvalid},
		{"negative interval", Policy{MaxInterval: -time.Second}, errs.KindInvalid},
		{"all zero", Policy{}, errs.KindInvalid},
		{"bytes only", Policy{MaxBytes: 10}, errs.KindUnknown},
		{"records only", Policy{MaxRecords: 10}, errs.KindUnknown},
		{"interval only", Policy{MaxInterval: time.Second}, errs.KindUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.p.Validate()
			if tc.want == errs.KindUnknown {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if errs.KindOf(err) != tc.want {
				t.Fatalf("Validate() kind = %v, want %v", errs.KindOf(err), tc.want)
			}
		})
	}
}

func TestPolicyAlways(t *testing.T) {
	if (Policy{MaxRecords: 1}).Always() != true {
		t.Fatalf("Always() = false for MaxRecords=1, want true")
	}
	if (Policy{MaxRecords: 2}).Always() {
		t.Fatalf("Always() = true for MaxRecords=2, want false")
	}
	if (Policy{MaxBytes: 1}).Always() {
		t.Fatalf("Always() = true for MaxBytes=1 alone, want false")
	}
}

func TestNewSchedulerFallsBackOnInvalidPolicy(t *testing.T) {
	c := clock.NewManualEpoch()
	s := NewScheduler(Policy{MaxBytes: -1}, c)
	if got := s.Policy(); got != DefaultPolicy() {
		t.Fatalf("Policy() = %+v, want DefaultPolicy()", got)
	}
}

func TestSchedulerBytesTrigger(t *testing.T) {
	c := clock.NewManualEpoch()
	p := Policy{MaxBytes: 100}
	s := NewScheduler(p, c)

	if s.Record(60) {
		t.Fatalf("Record(60) fired early with MaxBytes=100")
	}
	if !s.Record(40) {
		t.Fatalf("Record(40) should trigger at 100 accumulated bytes")
	}
	bytes, records := s.Pending()
	if bytes != 100 || records != 2 {
		t.Fatalf("Pending() = (%d, %d), want (100, 2)", bytes, records)
	}
}

func TestSchedulerRecordsTrigger(t *testing.T) {
	c := clock.NewManualEpoch()
	p := Policy{MaxRecords: 3}
	s := NewScheduler(p, c)

	if s.Record(1) {
		t.Fatalf("Record #1 fired early with MaxRecords=3")
	}
	if s.Record(1) {
		t.Fatalf("Record #2 fired early with MaxRecords=3")
	}
	if !s.Record(1) {
		t.Fatalf("Record #3 should trigger with MaxRecords=3")
	}
}

func TestSchedulerIntervalTrigger(t *testing.T) {
	c := clock.NewManualEpoch()
	p := Policy{MaxInterval: 10 * time.Millisecond}
	s := NewScheduler(p, c)

	// First flush is due immediately because LastSync starts at the zero
	// time, which clock.Elapsed treats as already expired.
	if !s.Due() {
		t.Fatalf("Due() = false before any Synced call, want true (first flush)")
	}
	s.Synced()
	if s.Due() {
		t.Fatalf("Due() = true immediately after Synced")
	}
	c.Advance(5 * time.Millisecond)
	if s.Due() {
		t.Fatalf("Due() = true before MaxInterval elapsed")
	}
	c.Advance(5 * time.Millisecond)
	if !s.Due() {
		t.Fatalf("Due() = false after MaxInterval elapsed")
	}
}

func TestSchedulerTriggersAreIndependent(t *testing.T) {
	c := clock.NewManualEpoch()
	// Bytes and records thresholds set high enough that only the interval
	// trigger can fire in this test.
	p := Policy{MaxBytes: 1 << 30, MaxRecords: 1 << 20, MaxInterval: time.Millisecond}
	s := NewScheduler(p, c)
	s.Synced()

	if s.Record(1) {
		t.Fatalf("Record fired on byte/record thresholds that were not reached")
	}
	c.Advance(2 * time.Millisecond)
	if !s.Due() {
		t.Fatalf("Due() = false once only the interval trigger has elapsed")
	}
}

func TestSchedulerSyncedResetsPending(t *testing.T) {
	c := clock.NewManualEpoch()
	s := NewScheduler(Policy{MaxRecords: 1}, c)
	s.Record(10)
	c.Advance(time.Second)
	s.Synced()

	bytes, records := s.Pending()
	if bytes != 0 || records != 0 {
		t.Fatalf("Pending() after Synced = (%d, %d), want (0, 0)", bytes, records)
	}
	if got := s.LastSync(); !got.Equal(c.Now()) {
		t.Fatalf("LastSync() = %v, want %v", got, c.Now())
	}
}

func TestSchedulerZeroIntervalNeverTriggersOnItsOwn(t *testing.T) {
	c := clock.NewManualEpoch()
	// MaxInterval disabled: only the byte threshold may fire.
	s := NewScheduler(Policy{MaxBytes: 1000}, c)
	c.Advance(time.Hour)
	if s.Due() {
		t.Fatalf("Due() = true with MaxInterval disabled and no bytes recorded")
	}
}
