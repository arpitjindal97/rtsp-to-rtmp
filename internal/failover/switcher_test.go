package failover

import (
	"testing"
	"time"
)

func TestSwitcherUsesPlaceholderUntilRandomAccessAndAfterTimeout(t *testing.T) {
	now := time.Unix(100, 0)
	s := NewSwitcher(3 * time.Second)

	if !s.ShouldEmitPlaceholder(now) {
		t.Fatal("new switcher did not start in placeholder mode")
	}
	if s.AcceptSource(false, now.Add(time.Second)) {
		t.Fatal("accepted a non-random-access frame while in placeholder mode")
	}
	if !s.AcceptSource(true, now.Add(2*time.Second)) {
		t.Fatal("did not accept a random-access source frame")
	}
	if s.ShouldEmitPlaceholder(now.Add(4 * time.Second)) {
		t.Fatal("entered placeholder mode before the frame timeout")
	}
	if !s.ShouldEmitPlaceholder(now.Add(5 * time.Second)) {
		t.Fatal("did not enter placeholder mode at the frame timeout")
	}
	if s.AcceptSource(false, now.Add(6*time.Second)) {
		t.Fatal("accepted a non-random-access frame after failover")
	}
	if !s.AcceptSource(true, now.Add(7*time.Second)) {
		t.Fatal("did not switch back on a random-access frame")
	}
}
