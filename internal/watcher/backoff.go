package watcher

import (
	"math/rand/v2"
	"time"
)

// Produces growing delays between reconnections attempts
type backoff struct {
	min, max time.Duration
	cur      time.Duration
}

func (b *backoff) next() time.Duration {
	if b.cur == 0 {
		b.cur = b.min
	} else {
		b.cur = min(b.cur*2, b.max)
	}
	spread := int64(b.cur / 5)
	return b.cur - time.Duration(spread) + time.Duration(rand.Int64N(2*spread+1))
}

func (b *backoff) reset() { b.cur = 0 }
