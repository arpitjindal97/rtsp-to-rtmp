package audio

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestRunnerSwitchesBetweenSourceAndSilence(t *testing.T) {
	runner := Runner{FrameTimeout: 80 * time.Millisecond, Silence: []byte{0x00}}
	source := make(chan []byte, 4)
	emitted := make(chan []byte, 32)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(ctx, source, func(frame []byte) error {
			emitted <- append([]byte(nil), frame...)
			return nil
		})
	}()

	waitForAudioFrame(t, emitted, []byte{0x00}, 500*time.Millisecond)
	source <- []byte{0x01}
	waitForAudioFrame(t, emitted, []byte{0x01}, 500*time.Millisecond)
	waitForAudioFrame(t, emitted, []byte{0x00}, 500*time.Millisecond)
	source <- []byte{0x02}
	waitForAudioFrame(t, emitted, []byte{0x02}, 500*time.Millisecond)

	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func waitForAudioFrame(t *testing.T, frames <-chan []byte, expected []byte, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case frame := <-frames:
			if bytes.Equal(frame, expected) {
				return
			}
		case <-timer.C:
			t.Fatalf("did not receive audio frame %x", expected)
		}
	}
}
