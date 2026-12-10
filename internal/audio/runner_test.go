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

func TestRunnerPacesBurstAtAACFrameCadence(t *testing.T) {
	runner := Runner{FrameTimeout: time.Second, Silence: []byte{0x00}}
	source := make(chan []byte, 4)
	type emission struct {
		frame []byte
		at    time.Time
	}
	emitted := make(chan emission, 32)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(ctx, source, func(frame []byte) error {
			emitted <- emission{frame: append([]byte(nil), frame...), at: time.Now()}
			return nil
		})
	}()

	source <- []byte{0x01}
	source <- []byte{0x02}
	source <- []byte{0x03}

	var sourceEmissions []emission
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for len(sourceEmissions) < 3 {
		select {
		case got := <-emitted:
			if !bytes.Equal(got.frame, []byte{0x00}) {
				sourceEmissions = append(sourceEmissions, got)
			}
		case <-deadline.C:
			t.Fatal("did not receive three source frames")
		}
	}

	minimumInterval := (time.Second * 1024 / SampleRate) / 2
	for i := 1; i < len(sourceEmissions); i++ {
		if delta := sourceEmissions[i].at.Sub(sourceEmissions[i-1].at); delta < minimumInterval {
			t.Fatalf("source frames emitted %s apart; want at least %s", delta, minimumInterval)
		}
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestRunnerBuffersEnoughBurstAudioToCoverCameraJitter(t *testing.T) {
	runner := Runner{FrameTimeout: 2 * time.Second, Silence: []byte{0x00}}
	source := make(chan []byte, 32)
	emitted := make(chan []byte, 64)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(ctx, source, func(frame []byte) error {
			emitted <- append([]byte(nil), frame...)
			return nil
		})
	}()

	for i := 1; i <= 20; i++ {
		source <- []byte{byte(i)}
	}

	sourceFrames := 0
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for sourceFrames < 10 {
		select {
		case frame := <-emitted:
			if bytes.Equal(frame, []byte{0x00}) {
				if sourceFrames > 0 {
					t.Fatalf("silence emitted after only %d buffered source frames", sourceFrames)
				}
				continue
			}
			sourceFrames++
		case <-deadline.C:
			t.Fatal("did not receive ten buffered source frames")
		}
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestRunnerKeepsSourceModeAcrossShortQueueGaps(t *testing.T) {
	modes := make(chan bool, 16)
	runner := Runner{
		FrameTimeout: 150 * time.Millisecond,
		Silence:      []byte{0x00},
		OnModeChange: func(silence bool) { modes <- silence },
	}
	source := make(chan []byte, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(ctx, source, func([]byte) error { return nil })
	}()

	select {
	case silence := <-modes:
		if !silence {
			t.Fatal("initial mode is not silence")
		}
	case <-time.After(time.Second):
		t.Fatal("initial mode change not received")
	}

	source <- []byte{0x01}
	select {
	case silence := <-modes:
		if silence {
			t.Fatal("source frame did not enter source mode")
		}
	case <-time.After(time.Second):
		t.Fatal("source mode change not received")
	}

	select {
	case silence := <-modes:
		if silence {
			t.Fatal("runner returned to silence before frame timeout")
		}
	case <-time.After(100 * time.Millisecond):
	}

	select {
	case silence := <-modes:
		if !silence {
			t.Fatal("unexpected source mode change")
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("runner did not return to silence after frame timeout")
	}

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
