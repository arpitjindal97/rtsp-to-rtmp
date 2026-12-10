package stream

import (
	"context"
	"fmt"
	"time"

	"github.com/arpitjindal97/rtsp-go/internal/failover"
)

type Frame struct {
	AU           [][]byte
	RandomAccess bool
}

type Runner struct {
	FPS          int
	FrameTimeout time.Duration
	Placeholder  [][]byte
	OnModeChange func(placeholder bool)
}

func (r *Runner) Run(ctx context.Context, source <-chan Frame, emit func(Frame) error) error {
	if r.FPS <= 0 {
		return fmt.Errorf("fps must be greater than zero")
	}
	if len(r.Placeholder) == 0 {
		return fmt.Errorf("placeholder access unit is empty")
	}

	switcher := failover.NewSwitcher(r.FrameTimeout)
	ticker := time.NewTicker(time.Second / time.Duration(r.FPS))
	defer ticker.Stop()
	placeholderMode := true
	if r.OnModeChange != nil {
		r.OnModeChange(true)
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case frame := <-source:
			if !switcher.AcceptSource(frame.RandomAccess, time.Now()) {
				continue
			}
			if placeholderMode {
				placeholderMode = false
				if r.OnModeChange != nil {
					r.OnModeChange(false)
				}
			}
			if err := emit(frame); err != nil {
				return err
			}

		case now := <-ticker.C:
			if !switcher.ShouldEmitPlaceholder(now) {
				continue
			}
			if !placeholderMode {
				placeholderMode = true
				if r.OnModeChange != nil {
					r.OnModeChange(true)
				}
			}
			if err := emit(Frame{AU: r.Placeholder, RandomAccess: true}); err != nil {
				return err
			}
		}
	}
}
