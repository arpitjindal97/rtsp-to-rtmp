package audio

import (
	"context"
	"fmt"
	"time"
)

const maxBufferedFrames = 64

type Runner struct {
	FrameTimeout time.Duration
	Silence      []byte
	OnModeChange func(silence bool)
}

func (r *Runner) Run(ctx context.Context, source <-chan []byte, emit func([]byte) error) error {
	if r.FrameTimeout <= 0 {
		return fmt.Errorf("frame timeout must be positive")
	}
	if len(r.Silence) == 0 {
		return fmt.Errorf("silent AAC access unit is empty")
	}

	interval := time.Second * 1024 / SampleRate
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastSource := time.Time{}
	silenceMode := true
	pending := make([][]byte, 0, maxBufferedFrames)
	sourceCh := source
	if r.OnModeChange != nil {
		r.OnModeChange(true)
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case frame, ok := <-sourceCh:
			if !ok {
				sourceCh = nil
				continue
			}
			lastSource = time.Now()
			if silenceMode {
				silenceMode = false
				if r.OnModeChange != nil {
					r.OnModeChange(false)
				}
			}
			if len(pending) == maxBufferedFrames {
				copy(pending, pending[1:])
				pending[len(pending)-1] = frame
			} else {
				pending = append(pending, frame)
			}

		case now := <-ticker.C:
			if !lastSource.IsZero() && now.Sub(lastSource) >= r.FrameTimeout {
				pending = pending[:0]
				if !silenceMode {
					silenceMode = true
					if r.OnModeChange != nil {
						r.OnModeChange(true)
					}
				}
			}

			frame := r.Silence
			if len(pending) > 0 {
				frame = pending[0]
				pending = pending[1:]
			}
			if err := emit(frame); err != nil {
				return err
			}
		}
	}
}
