package failover

import (
	"sync"
	"time"
)

type Switcher struct {
	mu           sync.Mutex
	frameTimeout time.Duration
	placeholder  bool
	lastSource   time.Time
}

func NewSwitcher(frameTimeout time.Duration) *Switcher {
	return &Switcher{
		frameTimeout: frameTimeout,
		placeholder:  true,
	}
}

func (s *Switcher) AcceptSource(randomAccess bool, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.lastSource = now
	if s.placeholder {
		if !randomAccess {
			return false
		}
		s.placeholder = false
	}
	return true
}

func (s *Switcher) ShouldEmitPlaceholder(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.placeholder && now.Sub(s.lastSource) >= s.frameTimeout {
		s.placeholder = true
	}
	return s.placeholder
}
