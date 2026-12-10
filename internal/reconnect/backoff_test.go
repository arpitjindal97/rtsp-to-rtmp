package reconnect

import (
	"testing"
	"time"
)

func TestBackoffDoublesAndCaps(t *testing.T) {
	backoff := NewBackoff(500*time.Millisecond, 3*time.Second)
	wanted := []time.Duration{
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		3 * time.Second,
		3 * time.Second,
	}
	for i, want := range wanted {
		if got := backoff.Next(); got != want {
			t.Fatalf("Next() call %d = %v, want %v", i+1, got, want)
		}
	}
	backoff.Reset()
	if got := backoff.Next(); got != 500*time.Millisecond {
		t.Fatalf("Next() after Reset() = %v", got)
	}
}
