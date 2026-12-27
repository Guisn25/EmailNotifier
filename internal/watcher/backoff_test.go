package watcher

import (
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	b := backoff{min: time.Second, max: 8 * time.Second}
	for i, base := range []time.Duration{1, 2, 4, 8, 8, 8} {
		base *= time.Second
		got := b.next()
		if lo, hi := base*8/10, base*12/10; got < lo || got > hi {
			t.Errorf("attempt %d: delay %v outside [%v, %v]", i+1, got, lo, hi)
		}
	}
	b.reset()
	if got := b.next(); got > 1200*time.Millisecond {
		t.Errorf("after reset: delay %v, want about 1s", got)
	}
}
