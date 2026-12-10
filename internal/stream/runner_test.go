package stream

import (
	"context"
	"testing"
	"time"
)

func TestRunnerSwitchesBetweenSourceAndPlaceholder(t *testing.T) {
	source := make(chan Frame, 4)
	emitted := make(chan string, 20)
	runner := Runner{
		FPS:          20,
		FrameTimeout: 100 * time.Millisecond,
		Placeholder:  [][]byte{[]byte("placeholder")},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = runner.Run(ctx, source, func(frame Frame) error {
			emitted <- string(frame.AU[0])
			return nil
		})
	}()

	waitForValue(t, emitted, "placeholder", 500*time.Millisecond)

	source <- Frame{AU: [][]byte{[]byte("ignored")}, RandomAccess: false}
	source <- Frame{AU: [][]byte{[]byte("source")}, RandomAccess: true}
	waitForValue(t, emitted, "source", 500*time.Millisecond)

	waitForValue(t, emitted, "placeholder", time.Second)

	source <- Frame{AU: [][]byte{[]byte("source-again")}, RandomAccess: true}
	waitForValue(t, emitted, "source-again", 500*time.Millisecond)
}

func waitForValue(t *testing.T, values <-chan string, wanted string, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case value := <-values:
			if value == wanted {
				return
			}
		case <-timer.C:
			t.Fatalf("did not receive %q", wanted)
		}
	}
}
