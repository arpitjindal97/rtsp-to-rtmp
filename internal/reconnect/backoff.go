package reconnect

import "time"

type Backoff struct {
	initial time.Duration
	maximum time.Duration
	current time.Duration
}

func NewBackoff(initial time.Duration, maximum time.Duration) *Backoff {
	return &Backoff{initial: initial, maximum: maximum}
}

func (b *Backoff) Next() time.Duration {
	if b.current == 0 {
		b.current = b.initial
		return b.current
	}
	b.current *= 2
	if b.current > b.maximum {
		b.current = b.maximum
	}
	return b.current
}

func (b *Backoff) Reset() {
	b.current = 0
}
